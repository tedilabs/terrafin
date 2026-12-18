# ADR 0002 · 워크스페이스를 격리하고 같은 state의 작업을 직렬화한다

2026-12-19 · 제안 · [결정 목록](README.md)

## 배경

프로젝트 하나를 단위로 잠그면 `dev`가 끝날 때까지 `prod`도 기다려야 한다.
반대로 같은 디렉터리에서 `workspace select`를 번갈아 실행하면 대상이 바뀔 수 있다.
환경 변수만 분리해도 원격 저장 실패 시 두 작업이 같은 `errored.tfstate`를 쓸 수 있다.

## 결정

워크스페이스마다 **계획부터 적용까지** 전용 실행 디렉터리를 유지한다.
이름이 달라도 실제 state가 같으면 같은 대기열에 넣는다.

### 실행 디렉터리

1. 그룹 제출 시 소스 버전을 고정한다. 원본 프로젝트와 상대 경로로 참조하는 로컬 모듈을
   같은 상대 구조로 복사한다. 저장하지 않은 편집기 내용은 포함하지 않는다. Git에 커밋하지 않은
   디스크상의 수정과 변수 파일은 포함한다. `.git`, `.terraform`, state·백업·plan 및
   terrafin 자체 데이터는 제외하고 `.terraform.lock.hcl`은 유지한다.
2. 대상별로 별도의 쓰기 가능한 복사본을 만든다. 하드 링크로 원본과 쓰기를 공유하지 않는다.
   [`path.cwd`](https://developer.hashicorp.com/terraform/language/expressions/references)를
   유지하려고 자식의 시작 디렉터리는 원본 프로젝트로 하고 `terraform -chdir=<복사본>`으로 실행한다.
   복사 범위 밖의 상대 참조를 재현하지 못하면 진단하고 중단한다.
3. 자식 환경에만 [`TF_WORKSPACE`와 `TF_DATA_DIR`](https://developer.hashicorp.com/terraform/cli/config/environment-variables)를
   지정한다. 원본의 `.terraform/environment`나 데몬의 전역 환경을 변경하지 않는다.
   `init`부터 [저장한 plan 적용](https://developer.hashicorp.com/terraform/tutorials/automation/automate-terraform)까지
   같은 절대 경로, CLI, 모듈, 프로바이더와 데이터 디렉터리를 쓴다.
4. 일반 실행 준비는 `init -input=false -lockfile=readonly`를 사용한다. 필요한 의존성이
   잠겨 있지 않으면 사용자가 `i`로 준비한다. `-upgrade`는 별도 동작이다.
   [공유 플러그인 캐시](https://developer.hashicorp.com/terraform/cli/config/config-file)를
   쓰는 init끼리는 같은 캐시 경로에 동시에 쓰지 않는다.
5. [로컬 백엔드](https://developer.hashicorp.com/terraform/language/backend/local)는 원본에서
   해석한 `path`와 `workspace_dir`의 절대 경로를 복사본의 `init -backend-config`에 전달한다.
   암묵적 로컬 백엔드는 복사본에만 명시적 `local` 블록을 추가한다. 원래 state의 위치를
   확인할 수 없으면 중단한다. 임시 디렉터리의 빈 state로 새 계획을 만들지 않는다.

### 실행 순서

코어가 모든 세션의 요청을 보고 아래 키를 기준으로 실행 순서를 정한다.

| 경합 대상 | 판별 기준 | 처리 |
| --- | --- | --- |
| 로컬 state | 원본의 정규화한 실제 state 파일 경로 | 같은 파일은 순차 실행 |
| S3 state | 스토리지 대상, 버킷, 접두사와 워크스페이스를 반영한 실제 객체 키 | 같은 객체는 순차 실행 |
| HCP·TFE state | 정규화한 서버 호스트와 영구 workspace ID | CLI 별칭·체크아웃·조직 표시 이름이 달라도 같은 ID는 순차 실행 |
| 프로젝트 변경 | 원본 프로젝트의 정규 경로 | 사용자가 요청한 `init`, 업그레이드, `fmt`, 워크스페이스 삭제는 해당 프로젝트의 다른 실행과 배타적 |

같은 키에서는 제출 순서를 지키고 다른 키는 세션별 한도 안에서 실행한다.
코어에서 차례를 기다리는 작업과 검토 대기는 실행 슬롯을 점유하지 않는다. 실행 중인
Terraform이 백엔드 잠금을 기다리는 시간은 슬롯에 포함한다. 삭제는 프로젝트와 해당
state 양쪽을 확보한다. 전용 폴더의 준비용 init은 원본 프로젝트를 잠그지 않는다.

같은 데몬 밖의 작업은 [Terraform의 state 잠금](https://developer.hashicorp.com/terraform/language/state/locking)에
의존한다. [S3](https://developer.hashicorp.com/terraform/language/backend/s3)는 예를 들어
`use_lockfile = true`를 확인한다. 대상이나 잠금 지원이 불명확하면 쓰기를 막는다.
잠금 실패를 `-lock=false`나 자동 `force-unlock`으로 우회하지 않는다.

## 대안과 결과

작업 디렉터리 재사용보다 준비 시간과 디스크 사용량이 늘어난다. 대신 한 작업이 실패해도
다른 작업의 데이터와 복구 파일을 덮어쓰지 않는다. 원본을 변경하는 `fmt`와 사용자가
승인한 의존성 잠금 파일 갱신은 복사본에서 실행하는 plan과 구별한다.

이 방식은 프로바이더나 `local-exec`를 샌드박스에 가두지 않는다. 두 state가 같은 외부
객체를 관리하거나 같은 절대 경로에 쓰는 상황도 막지 못한다. 실행 전 프로젝트와 실제 대상을
표시하고, 격리가 성립하지 않는 구성을 발견하면 병렬 실행을 중단한다.
