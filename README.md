# Tokennori

여러 AI 구독 계정의 사용량과 남은 한도를 한 화면에서 보는 대시보드.

- 대상: Codex CLI, Claude Code, Hermes Agent (여러 계정)
- 보여 주는 것: 계정별 남은 한도(%)와 초기화 시간, 모델별 토큰 사용량
- 원칙: 기록은 실행 컴퓨터 안에서만 읽고 외부로 보내지 않는다. 실제 화면은 비공개 네트워크에서만 연다.

진행 계획은 [docs/PLAN.md](docs/PLAN.md)를 따른다.

## 개발 환경

Go 1.27 이상. 외부 모듈은 SQLite(`modernc.org/sqlite`, 순수 Go)만 쓴다.

```bash
git config core.hooksPath .githooks   # 커밋 직전 비밀값 검사 (gitleaks 필요)
go vet ./... && go test ./...
go build -trimpath -ldflags "-s -w" -o bin/tokennori ./cmd/tokennori
```

Codex, Claude Code, Hermes 기록 수집은 다음처럼 실행한다. 기본 설정 파일이 없어도 계정을 자동으로 찾는다.

```bash
tokennori collect
tokennori collect --config /home/example/config.json --db /home/example/tokennori.db
```

설정 예시 (`config.json`, 가짜 경로):

```json
{"timezone": "Asia/Seoul", "codex": [{"home": "/home/example/.codex", "name": "계정 A"}], "claude": [{"home": "/home/example/.claude", "name": "계정 A"}], "hermes": [{"home": "/home/example/.hermes", "name": "계정 A"}], "skip_auto_discovery": false}
```

- 저장 위치: `~/.local/share/tokennori/tokennori.db` (권한 600). 처음 한 번 전체를 읽고, 이후에는 늘어난 부분만 읽는다.
- 토큰 기준: 입력은 캐시를 뺀 새 입력, 캐시 읽기·캐시 쓰기·출력(추론 포함)은 따로 센다.
- 아직 읽지 않는 것: Codex 보관 기록(`archived_sessions/`, `.jsonl.zst`).

> 상태: MVP 1 진행 중 (수집기)

## 상태 확인과 자동 수집

```bash
tokennori status
tokennori status --tz Asia/Seoul --raw
```

가짜 기록의 출력 예:

```text
Tokennori 상태 — 2026-11-24 16:40 (Asia/Seoul)

[한도] 회사가 준 값만 표시
출처    계정    종류    사용    초기화
codex   계정 A  주간    11%     11-26 09:46 (1일 17시간 뒤)

[토큰] 오늘 (11-24 00:00부터)
출처    계정    모델     건수  새 입력  캐시 읽기  캐시 쓰기  출력
codex   계정 A  model-x  120   1.2만    340.5만    0          8.1만
```

시간대를 지정하지 않으면 시스템 지역 시간을 쓴다. 자동 수집을 설치하거나 해제하려면
각각 `deploy/install.sh`, `deploy/install.sh --uninstall`을 실행한다. 해제해도 DB는 남는다.
