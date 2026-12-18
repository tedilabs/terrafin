# 실행 구조와 복구

[제품 설계](design.md) · [터미널 화면](tui.md) · [ADR](adr/README.md) · [검증 시나리오](verification.md)

터미널을 닫아도 코어가 실행을 계속 관리한다. 터미널이 서로 달라도 두 작업이
같은 state를 사용하면 한 작업이 끝난 뒤 다음 작업을 시작한다.

```text
 Terminal A    terrafin       Session 7f21 ─┐
                                            ├─ Unix socket ─ Go core
 Terminal B    terrafin -a    Session b034 ─┘                  │
                                           ┌───────────────────┼──────────────────┐
                                      SQLite                Scheduler      Private files
                                sessions, runs, logs           │           plans, recovery
                                                ┌──────────────┴──────────────┐
                                         terraform (dev)               terraform (prod)
                                                │                             │
                                           state A + lock                state B + lock
```

## 누가 무엇을 소유하는가

| 구성 요소 | 책임 |
| --- | --- |
| CLI와 TUI | 실행 옵션 해석, 세션 선택, 화면·필터·커서, 대상 확인과 승인 입력 |
| 세션 코어 | 프로젝트 탐색, 사용자별 연결과 제어권, 요청 중복 방지, 기록 조회와 이벤트 전송 |
| 스케줄러 | 전체 대상을 개별 run으로 분해, 세션별 동시 실행 한도, 프로젝트·state 경합과 취소 처리 |
| Terraform 실행기 | 대상 검증, 작업 폴더와 자식 환경 구성, 명령 실행, 종료 코드·출력 해석, 복구 파일 관리 |

하나의 Go 바이너리에서 TUI와 코어를 별도 프로세스로 실행한다.
[ADR 0003](adr/0003-session-daemon.md)의 소켓으로 버전이 있는 JSON 요청과 이벤트를
교환한다. 요청에는 세션 ID, 요청 ID, 동작과 대상 ID를 넣는다. 코어는 제어권을 확인하고
같은 요청 ID를 다시 받으면 기존 결과를 반환한다. 클라이언트는 임의 셸 명령이나
plan 파일 경로를 지정할 수 없다.

### 세션의 수명

1. 새로 실행하면 코어가 세션과 탐색 범위, 비밀이 없는 유효 설정을 저장한다.
   같은 저장소에서 동시에 시작한 다른 터미널에는 별도 세션을 준다.
2. 실행 요청이 들어오면 제출한 터미널의 환경을 해당 작업에만 전달한다.
   데몬이 처음 시작될 때의 계정·프로필을 다른 세션에 암묵적으로 물려주지 않는다.
   코어는 자격 증명과 `TF_VAR_*` 등 환경 원문을 DB나 로그에 쓰지 않는다. 제출 후 인증이
   만료되면 실행을 실패로 기록하고 재인증 후 새로 검토한다.
3. `q`, 터미널 종료나 연결 단절 시 마지막 화면·경로·선택 ID만 남긴다. 승인 UI의
   체크 표시와 입력은 버린다. 코어는 이미 승인되어 대기 중인 작업과 실행 중인 자식을 계속 관리한다.
4. `--resume`으로 고른 세션에서 마지막으로 저장한 화면과 현재 상태를 읽는다.
   스냅샷 시점의 이벤트 순번 뒤부터 구독해 접속 중 도착한 결과도 읽는다.
   새 요청에는 현재 터미널의 인증을 사용한다. 원래 경로가 없으면 기록만 연다.
   계정이나 입력이 달라져 기존 계획과 일치하는지 확인할 수 없으면 다시 계획한다.

## 한 프로젝트에서 동시에 실행하기

예를 들어 두 세션의 `network/prod`가 같은 S3 객체를 사용하고 `network/dev`만 다른 객체를 쓴다.

| 시점 | 세션 A | 세션 B |
| --- | --- | --- |
| 1 | `dev`와 `prod` plan을 동시에 실행 | 같은 `prod` plan 요청. 선행 run ID를 표시하고 대기 |
| 2 | `prod` 계획이 끝나 검토 중. 잠금을 반납 | `prod` 계획 시작 |
| 3 | `dev`만 승인해 적용 | `prod`를 승인해 적용. 두 apply는 겹칠 수 있다 |
| 4 | 이전 `prod` 계획이 무효가 되어 재계획 필요 | `prod` 적용 완료 |

코어는 [서버 ID와 CLI 이름](adr/0001-local-execution.md)을 매핑하고
[실제 state 키와 실행 폴더](adr/0002-isolated-workspaces.md)를 구한다. 그룹에 명단과
검증 결과를 저장한 뒤 실행 가능 대상마다 run을 만든다. 확정 후에 생긴 워크스페이스는
다음 요청부터 포함한다. 대기 중 프로젝트가 바뀌거나 대상이 사라지면 그 항목을 중단한다.

로컬과 S3에서 [`workspace list -json`](https://developer.hashicorp.com/terraform/cli/commands/workspace/list)으로
목록을 읽을 때는 호출자의 `TF_WORKSPACE`를 제거한다. HCP·TFE는 서버의 기존 대상만 조회하고
단일 이름은 한 행으로 표시한다. CLI에서 구조화된 출력을 지원하지 않거나 목록의 형식을
판단할 수 없으면 진단한다. 출력 파싱 실패를 빈 프로젝트로 취급하지 않는다.

### 계획부터 승인까지

| 단계 | 동작과 판정 |
| --- | --- |
| 준비 | 대상, 실행 모드, 잠금, CLI 버전, 소스·모듈·의존성 잠금 파일, 적용할 입력을 확인한다. 이때 실패한 대상에는 plan을 만들지 않는다 |
| 계획 | `terraform plan -input=false -json -detailed-exitcode -out=<전용 파일>`에 잠금 대기 시간을 적용한다. 파괴는 `-destroy`, 갱신은 `-refresh-only`를 쓴다 |
| 결과 | [상세 종료 코드](https://developer.hashicorp.com/terraform/cli/commands/plan) 0은 변경 없음, 2는 변경 있는 성공, 1은 오류다. 리소스 수가 모두 0이어도 출력값만 바뀔 수 있어 종료 코드로 판단한다 |
| 검토 | `terraform show`로 저장한 계획의 변경·경고를 보여 준다. 대상, 작업 모드, 입력 파일, 타깃 주소, 변경 수와 계획 식별자를 함께 확인한다 |
| 승인 | 선택한 plan ID와 파일 해시를 고정하고 새 apply run을 만든다. 상태가 바뀐 계획이나 이미 소비한 승인은 재사용하지 않는다 |
| 적용 | 실행 직전 대상과 계획을 재검사하고 [`terraform apply -input=false -json <저장한 파일>`](https://developer.hashicorp.com/terraform/cli/commands/apply)에 잠금 대기 시간을 지정한다. 저장한 plan에는 CLI의 추가 확인이 없다 |

변수 파일은 Terraform의 기본 로딩 규칙을 유지하고, 프로젝트 안의 `<CLI 이름>.tfvars`가
있으면 plan에 `-var-file`로 한 번만 추가한다. 경로가 프로젝트 밖으로 벗어나면 거부한다.
입력 대화가 필요한 실행은 누락된 입력을 안내하고 중지한다. 실행기는 [인자 배열](https://pkg.go.dev/os/exec)을
직접 구성하고 외부 `TF_CLI_ARGS*`, 작업 디렉터리·워크스페이스 지정, 디버그 로그 설정을
그대로 전달하지 않는다. `-target`과 `-replace`는 사용자가 선택한 주소를 검증한 뒤
계획 단계에서만 추가한다. 타깃 계획과 프로젝트 전체 계획을 교차 사용하지 않는다.

승인은 세션, 실제 state 키, 계획 ID·해시, 소스와 입력, CLI 버전, 작업 모드와 타깃에
묶인다. 승인 전후에 조건이 바뀌거나 다른 run이 같은 state를 수정하면 계획을 무효화한다.
외부 변경에 대한 Terraform의 오래된 plan 거부도 그대로 전달한다. 실패, 만료, 취소,
데몬 재시작으로 잃어버린 계획을 다시 만들어 자동 적용하지 않는다.

## Run의 상태와 취소

```text
 queued ────────────> running ─────────────> succeeded / failed
   │                     │
   └─> canceled          └─> canceling ──> canceled / succeeded / failed

 lost owner or uncertain result ──────────> interrupted
 state write failure ─────────────────────> recovery required
```

계획 run은 결과를 기록하고 종료한다. 검토 대기는 그룹 내 대상의 상태다.
한 그룹 안에서 성공·실패·취소·변경 없음·검토 대기 수를 각각 집계한다.

- **대기 중**인 run은 큐에서 제거한다. 검토 대기를 취소하면 해당 계획을 폐기한다.
- **실행 중**에는 코어가 그 run의 Terraform에만 `SIGINT`를 한 번 보내고 출력을 끝까지
  수집한다. 취소를 반복해도 두 번째 신호를 자동으로 보내지 않는다. 프로세스가 끝나기
  전에는 잠금과 실행 슬롯을 반납하지 않는다. 이미 끝났다면 실제 결과가 우선한다.
- **변경 중단**은 롤백을 뜻하지 않는다. 종료 코드와 취소 여부를 기록하고 state를
  다시 확인한다. 결과가 불확실하면 재시도를 막고 전체 계획으로 차이를 확인하도록 안내한다.
- **데몬 장애** 뒤에는 실행 중이던 작업을 `interrupted`로 표시한다. 남은 자식, 잠금과
  state를 확인하기 전까지 같은 대상의 쓰기를 막는다. PID만 보고 다른 프로세스를 종료하지
  않는다. 미실행 요청도 원래 실행 환경을 잃었으므로 자동 재제출하지 않는다.

## State 작업

- 주소는 `state list`로 조회한다. 상세 정보는 메모리에서 민감 값을 가린 뒤 표시한다.
  [`show -json`](https://developer.hashicorp.com/terraform/cli/commands/show)의 원문과
  `state pull`의 표준 출력은 로그로 보내지 않는다.
- [`state mv`](https://developer.hashicorp.com/terraform/cli/commands/state/mv)와
  [`state rm`](https://developer.hashicorp.com/terraform/cli/commands/state/rm)은
  같은 워크스페이스의 구체적인 인스턴스 주소로 제한한다. `-dry-run`의 결과를 확인받고,
  차례가 오면 대상과 state의 `lineage`·`serial`을 다시 검사하고 [`state pull`](https://developer.hashicorp.com/terraform/cli/commands/state/pull)로 복구본을 확보한다.
  변경 감지나 백업 실패 시 중단한다. 미리보기와 실제 명령은 별도의 잠금 구간이므로
  외부 작업과 경합할 수 있다는 점을 알린다.
- [빈 워크스페이스 삭제](https://developer.hashicorp.com/terraform/cli/commands/workspace/delete)는
  전체 주소와 활성 작업을 다시 확인한다. 로컬·S3는 전용 관리 환경에서 대상과 다른
  워크스페이스를 선택해 `workspace delete`를 쓴다. HCP·TFE는 Local·권한·영구 ID를
  재확인하고 [서버의 안전 삭제](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/workspaces)만
  요청한다. 확인 실패나 기능 미지원 시 강제 삭제로 전환하지 않는다.

## 기록과 복구 파일

| 위치 (`~/.local/state/terrafin/` 기준) | 내용 | 수명 |
| --- | --- | --- |
| `terrafin.db` | 세션·프로젝트·그룹·run 관계, 결과, 마스킹한 이벤트 | 마지막 활동 후 기본 30일. 연결·실행·대기·복구 중인 세션은 정리하지 않는다 |
| `work/<run-id>/` | 실행 복사본, 전용 데이터 디렉터리, 저장한 plan | 일반 작업은 종료 시 정리한다. 변경 있는 계획은 생성 후 1시간 이내에 적용을 시작해야 하며 적용이 끝날 때까지 같은 폴더를 쓴다 |
| `recovery/<session-id>/<run-id>/` | 변경 전 state 복구본이나 저장 실패 시 `errored.tfstate` | 일반 로그 정리와 분리한다. 복구 확인 전 자동 삭제하지 않는다 |

디렉터리는 소유자 전용(`0700`), 기록과 민감 파일은 `0600`으로 만든다.
[plan과 state](https://developer.hashicorp.com/terraform/language/manage-sensitive-data)는
민감한 원문을 포함할 수 있다. 임시 작업 폴더까지 같은 보호 범위를 적용한다.
만료·취소·무효화된 plan은 실행 전에 제거한다. 데몬 재기동 시에는 실행 중인 자식과
복구 파일의 유무를 먼저 확인한 뒤 남은 임시 폴더를 정리한다.

각 이벤트에는 세션 내 증가 순번, run ID, 시각, 단계, 출력 채널과 내용을 붙인다.
[Terraform JSON 이벤트](https://developer.hashicorp.com/terraform/internals/machine-readable-ui)에서
작업 종류, 주소, 진행률, 변경 수, 진단 요약 등 허용한 정보만 추출한다.
민감 속성, 환경 원문, 출력값, 프로비저너 전문과 제어 문자는 저장·표시 전에 제거한다.
구조를 모르는 메시지는 원문을 기록하지 않고 유형과 누락 이유를 표시한다.

이벤트는 저장 후 전송한다. 재연결 시 마지막 순번 이후를 조회하고 전체 로그는 run별로
페이지 단위로 읽는다. 저장 공간이 부족하면 새 실행을 막고 진행 중인 Terraform의 출력은
계속 소비한다. 누락 구간과 확인되지 않은 결과를 표시한다.

원격 저장 실패 시에는 실행 폴더를 지우기 전에 복구 파일을 확보한다. 실패하면 원래
폴더를 보존한다. 화면에 대상, 파일 경로, 마지막 결과와 잠금 확인 방법을 표시한다.
복구 전 해당 state의 쓰기를 차단하고 state 업로드나 잠금 해제를 자동으로 수행하지 않는다.
