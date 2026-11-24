# Tokennori

여러 AI 구독 계정의 사용량과 남은 한도를 한 화면에서 보는 대시보드.

- 대상: Codex CLI, Claude Code, Hermes Agent (여러 계정)
- 보여 주는 것: 계정별 남은 한도(%)와 초기화 시간, 모델별 토큰 사용량
- 원칙: 기록은 실행 컴퓨터 안에서만 읽고 외부로 보내지 않는다. 실제 화면은 비공개 네트워크에서만 연다.

진행 계획은 [docs/PLAN.md](docs/PLAN.md)를 따른다.

## 개발 환경

Go 1.27 이상. 외부 모듈 없이 표준 라이브러리만 쓴다.

```bash
git config core.hooksPath .githooks   # 커밋 직전 비밀값 검사 (gitleaks 필요)
go vet ./... && go test ./...
go build -trimpath -ldflags "-s -w" -o bin/tokennori ./cmd/tokennori
```

> 상태: MVP 1 진행 중 (수집기)
