# Tokennori

여러 AI 구독 계정의 사용량과 남은 한도를 한 화면에서 보는 대시보드.

- 대상: Codex CLI, Claude Code, Hermes Agent (여러 계정)
- 보여 주는 것: 계정별 남은 한도(%)와 초기화 시간, 모델별 토큰 사용량
- 원칙: 기록은 실행 컴퓨터 안에서만 읽고 외부로 보내지 않는다. 공식 한도 조회에는 로그인 토큰을 해당 회사에 보낸다. 실제 화면은 비공개 네트워크에서만 연다.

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
- 한도 %는 각 회사의 공식 사용량에서 읽기 전용으로 조회한다. 로그인 토큰을 갱신하지 않는다. 설정에 `"official_limits": false`를 넣으면 조회하지 않는다.
- 아직 읽지 않는 것: Codex 보관 기록(`archived_sessions/`, `.jsonl.zst`).

NAS 배포(비공개 주소·nginx·타이머)는 [docs/DEPLOY.md](docs/DEPLOY.md)를 따른다.

> 상태: MVP 2 진행 중 (웹 화면)

## 상태 확인과 자동 수집

```bash
tokennori status
tokennori status --tz Asia/Seoul --raw
```

가짜 기록의 출력 예:

```text
Tokennori 상태 — 2026-11-24 16:40 (Asia/Seoul)

[한도] 회사가 준 값만 표시
출처    계정    도구  종류    사용    초기화
codex   계정 A  CLI   주간    11%     11-26 09:46 (1일 17시간 뒤)

[토큰] 오늘 (11-24 00:00부터)
출처    계정    도구  모델     건수  새 입력  캐시 읽기  캐시 쓰기  출력
codex   계정 A  CLI   model-x  120   1.2만    340.5만    0          8.1만
```

시간대를 지정하지 않으면 시스템 지역 시간을 쓴다. 자동 수집을 설치하거나 해제하려면
각각 `deploy/install.sh`, `deploy/install.sh --uninstall`을 실행한다. 해제해도 DB는 남는다.

## 웹 화면 만들기

설정에 웹 폴더와 Hermes의 청구 경로별 구독 이름을 적는다. 이름이 같은 기록은 한 계정에 모인다.

```json
{"timezone":"Asia/Seoul","web_dir":"~/tokennori-web","hermes":[{"home":"~/.hermes","name":"Hermes","providers":{"anthropic":"계정 C","openai-codex":"계정 B"}}]}
```

`tokennori collect`가 끝나면 폴더에 `index.html`과 `data.json`을 만든다. 이미 수집한 기록으로 화면만 만들려면 `tokennori web --web-dir ~/tokennori-web`을 실행한다. `--web-dir`은 설정값보다 우선한다. 웹 서버로 해당 폴더를 제공하고 비공개 네트워크에서 연다. 가짜 예시는 `testdata/web/data.json`이다.
