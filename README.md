# terrafin

여러 Terraform 프로젝트의 워크스페이스를 한 터미널에서 탐색하고, 같은 프로젝트의
서로 다른 워크스페이스에서 `plan`과 `apply`를 병렬로 실행하기 위한 Go 기반 TUI입니다.
이름은 거북이 테라핀(terrapin)에서 따왔습니다.

현재 설계 단계입니다. 아직 실행 가능한 `terrafin` 바이너리는 없습니다.

## 설계 문서

- [제품 설계](docs/design.md)에서 `terrafin`, `--all`, `--resume`의 동작과 설정 방법을 확인하세요.
- [터미널 화면과 조작](docs/tui.md)에서 탐색, 일괄 승인, 로그와 state 관리 흐름을 살펴보세요.
- [실행 구조와 복구](docs/architecture.md)에서 병렬 실행과 백그라운드 세션의 동작을 확인하세요.
- [아키텍처 결정 기록](docs/adr/README.md)에서 결정의 근거와 채택 상태를 볼 수 있습니다.
- [설계 검증](docs/verification.md)에서 Terraform CLI 실험 결과와 구현 후 통과 기준을 구분해 정리했습니다.

## 기여하기

[기여 가이드](CONTRIBUTING.md)에 작업용 브랜치와 worktree, 검증 방법, 리뷰와 머지 절차를 정리했습니다.
