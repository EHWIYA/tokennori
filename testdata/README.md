# 가짜 샘플 데이터

Go 테스트의 `testdata/` 폴더(빌드에서 제외)에는 **가짜 데이터만** 둔다. 실제 기록 파일을 복사하지 않는다.

- 계정: `account-a@example.com`, `account-b@example.com` 같은 예시 주소만 쓴다.
- 경로: `~/example/...`처럼 가짜 경로만 쓴다.
- 토큰 수·한도 %는 임의 값으로 만든다.

- 웹 샘플 다시 만들기: `TOKENNORI_UPDATE_DEMO_FIXTURE=1 go test ./cmd/tokennori -run TestDemoFixture`
