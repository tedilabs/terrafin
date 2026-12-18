# terrafin

여러 Terraform 프로젝트의 워크스페이스를 한 터미널에서 탐색하고, 같은 프로젝트의
서로 다른 워크스페이스에서 `plan`과 `apply`를 병렬로 실행하기 위한 Go 기반 TUI입니다.
이름은 거북이 테라핀(terrapin)에서 따왔습니다.

현재 설계 단계입니다. 아직 실행 가능한 `terrafin` 바이너리는 없습니다.

## 설계 문서

- [제품 설계](docs/design.md)에서 `terrafin`, `--all`, `--resume`의 동작과 설정 방법을 확인하세요.
- [터미널 화면과 조작](docs/tui.md)에서 탐색, 일괄 승인, 로그와 state 관리 흐름을 살펴보세요.
