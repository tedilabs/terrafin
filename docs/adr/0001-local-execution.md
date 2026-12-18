# ADR 0001 · Terraform은 로컬에서 실행한다

2026-12-19 · 채택 · [결정 목록](README.md)

## 배경

state를 어디에 저장할지와 plan·apply를 어디에서 실행할지는 별개다.
[HCP Terraform의 실행 모드](https://developer.hashicorp.com/terraform/cloud-docs/workspaces/settings)에
따라 같은 CLI 명령이 서버 작업으로 위임될 수 있다. terrafin은 사용자의 컴퓨터에서
실행하는 작업만 관리한다.

## 결정

Go로 작성한 코어가 사용자의 Terraform CLI를 자식 프로세스로 실행한다. 로컬 파일,
S3, HCP Terraform 및 Terraform Enterprise(TFE)의 Local 모드를 처음부터 지원한다.
원격 실행을 시작하거나 서버의 실행 모드를 바꾸지 않는다.

| 구성 예시 | CLI 이름 (`TF_WORKSPACE`) | 실제 state 대상 |
| --- | --- | --- |
| `local`, 기본 경로 | `dev` | 원본의 `terraform.tfstate.d/dev/terraform.tfstate` |
| `s3`, `key = "net.tfstate"` | `default` / `dev` | `net.tfstate` / `env:/dev/net.tfstate` (기본 접두사) |
| `cloud`, `workspaces.name = "network-dev"` | `network-dev` | 서버의 `network-dev` 한 개 |
| `cloud`, `workspaces.tags = ["network"]` | `network-dev` | 태그와 프로젝트 조건을 만족하는 `network-dev` |
| `backend "remote"`, `workspaces.name = "network-dev"` | `default` | 서버의 `network-dev` 한 개 |
| `backend "remote"`, `workspaces.prefix = "network-"` | `dev` | 서버의 `network-dev` |

[`cloud` 블록](https://developer.hashicorp.com/terraform/language/terraform)과
[`remote` 백엔드](https://developer.hashicorp.com/terraform/language/backend/remote)의
이름을 별도로 해석한다. 모호한 변환, 여러 이름이 같은 대상을 가리키는 경우에는
중복 실행하지 않고 사용자에게 매핑을 보여 준다.

### HCP·TFE에서 실행 전 확인할 사항

1. 구성에 지정된 호스트·조직과 프로젝트, 태그 또는 접두사 조건으로 기존 워크스페이스를
   조회한다. TFE의 자체 호스트를 존중한다. [Workspaces API](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/workspaces)의
   페이지를 끝까지 읽고 서버 ID, 전체 이름, 유효한 `execution-mode`를 확인한다.
2. 초기화 전과 각 실행 직전에 ID와 Local 모드를 재확인한다. 원격·에이전트,
   권한 부족, 모드 미확인, 사라진 이름, 같은 이름의 새 ID는 실행하지 않는다.
   검색·초기화 중 워크스페이스를 자동 생성하거나 태그를 변경하지 않는다.
3. 확인 직후 모드가 바뀌어도 원격 run을 만들지 못하도록 CLI 버전별로 로컬 실행을
   강제하는 동작을 검증한다. Terraform 1.16.3의 [cloud 구현](https://github.com/hashicorp/terraform/blob/v1.16.3/internal/cloud/backend.go)과
   [remote 구현](https://github.com/hashicorp/terraform/blob/v1.16.3/internal/backend/remote/backend.go)은
   `TF_FORCE_LOCAL_BACKEND=1`을 인식한다. 이는 내부 동작이므로 호환성을 검증한 버전에만
   자식 프로세스에 설정한다. 검증하지 못한 조합은 진단과 조회만 제공한다.
4. Local 모드에서 서버의 변수 세트가 주입된다고 가정하지 않는다. 로컬 입력과
   자격 증명을 확인한다. 단일 이름 연동에서는 워크스페이스 생성·삭제를 끈다.

## 대안과 결과

- HCP·TFE에 실행을 맡기면 원격 큐, 승인, 취소와 로컬 세션을 동기화해야 한다.
  원격 실행은 제외한다. API는 대상 확인과 명시적으로 승인한 안전 삭제에만 직접 사용한다.
- Terraform 내부 실행 엔진을 내장하면 프로젝트마다 다른 CLI 버전과 동작을 맞춰야 한다.
  대신 CLI 버전과 지원 기능을 기록하고, 새 버전의 적용 여부를 [검증 시나리오](../verification.md)로 판단한다.
