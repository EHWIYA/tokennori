# 작업 규칙 (공개)

이 저장소는 공개 저장소다. 사람과 AI 에이전트 모두 아래 규칙을 따른다.

## 흐름

- 작업 하나 = Issue 하나 = 브랜치 하나 = PR 하나. `main`에는 PR로만 반영한다.
- 필수 검사 `test`(gofmt·vet·`go test ./...`·gitleaks)가 통과해야 병합한다.
- 검사와 배포는 `ci.yml` 하나다. PR은 검사만, `main`은 검사 통과 뒤 바뀐 부분에 맞춰 Vercel 화면(`vercel`)과 데모(`pages`)를 병렬 배포한다. 배포 결과는 실제 주소에서 따로 확인한다.

## 데이터와 비밀값

- 저장소에는 코드와 가짜 데이터만 올린다. 테스트·데모·문서·예시에는 가짜 계정(계정 A/B/C)·가짜 모델·예시 주소(`example.com`)만 쓴다.
- 실제 사용량, 계정 이름·이메일, 집 경로, 비공개 주소, 배포 ID·DB 이름 같은 운영 기록은 올리지 않는다. 운영 기록은 저장소 밖 비공개 문서에 둔다.
- 비밀값은 NAS의 권한 600 파일(systemd `LoadCredential`)과 GitHub Actions 시크릿에만 둔다. 로그·PR·Issue에 값을 출력하지 않는다. 공개 저장소의 Actions 로그는 누구나 볼 수 있다.
- 실제 데이터를 쓰는 검사는 Actions에서 돌리지 않는다.
- 커밋 전에 `git config core.hooksPath .githooks`로 gitleaks 검사를 켠다.

## 화면 변경 검사

- `go run ./cmd/tokennori demo --web-dir <폴더>`로 가짜 데이터 화면을 만들어 PC 1280px·휴대폰 390px·320px, 밝은·어두운 모드, 오늘·7일·30일을 모두 확인한다. 문서 너비가 화면 폭을 넘으면 안 된다.
- 클라우드 화면은 `TOKENNORI_TEST_CHROMIUM=<chromium 경로> go test -run TestCloudBrowser ./internal/cloud/`로 확인한다.
