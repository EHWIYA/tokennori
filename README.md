# Tokennori

여러 AI 구독 계정(Codex·Claude Code·Hermes Agent)의 **남은 한도 %와 모델별 토큰 사용량**을 한 화면에서 보는 개인 대시보드.
NAS 한 대에서 5분마다 기록을 모으고, 휴대폰·PC 브라우저로 본다. 상주 프로그램 없이 Go 실행 파일 하나와 정적 파일로 동작한다.

![데모 화면 (가짜 데이터)](docs/images/demo-desktop.png)

<img src="docs/images/demo-mobile.png" alt="휴대폰 폭 데모 화면 (가짜 데이터)" width="260">

> 위 화면은 `tokennori demo`가 만든 **가짜 데이터**다. 실제 화면은 비공개 네트워크(Tailscale·집 LAN)에서만 연다.

## 왜 만들었나

구독 계정이 여러 개이고, 같은 계정을 CLI와 에이전트(Hermes)가 함께 쓰면 "지금 어느 계정이 얼마나 남았는지"를 알기 어렵다.
CLI 기록 파일만 보면 한도 %가 며칠 전 값으로 남는다. 실제로 공식 값과 대조했을 때 **실제 47%인 계정이 2%로 보였다**.
그래서 한도 %는 각 회사의 공식 사용량에서 받고, 사용처(CLI·Claude Code·Hermes)와 모델별 토큰은 로컬 기록에서 모은다.

## 빠른 시작 (데모, 실제 기록 필요 없음)

Go 1.27 이상만 있으면 된다.

```bash
git clone https://github.com/EHWIYA/tokennori.git && cd tokennori
go run ./cmd/tokennori demo --web-dir ./demo-web    # 터미널에 표 + 웹 파일 생성
cd demo-web && python3 -m http.server 8000           # http://localhost:8000
```

`demo`는 임시 DB에 가짜 계정 3개·30일치 기록을 넣고 실제 수집 경로(저장소 → 표·웹)를 그대로 실행한다. 홈 폴더의 실제 기록·설정은 읽지 않는다.

## 동작 방식

```mermaid
flowchart LR
  subgraph 로컬 기록 [로컬 기록 · 읽기 전용]
    A[Codex 세션 JSONL] --> C
    B[Claude Code 세션 JSONL] --> C
    H[Hermes state.db] --> C
  end
  O[공식 사용량<br/>ChatGPT · Anthropic] -->|한도 %| C
  C[tokennori collect<br/>5분 타이머] --> D[(SQLite)]
  D --> S[tokennori status<br/>터미널 표]
  D --> W[index.html + data.json]
  W --> N[nginx<br/>Tailscale·LAN만 허용] --> P[휴대폰 · PC]
```

| 부분 | 내용 |
|---|---|
| 이어 읽기 | 파일마다 읽은 위치·inode를 기억해 늘어난 줄만 읽는다. 쓰다 만 마지막 줄은 다음에 읽는다. 대상이 아닌 긴 줄은 앞 512바이트만 보고 버린다 |
| 중복 제거 | Codex는 응답 ID, Claude는 메시지 ID(한 메시지가 여러 줄에 반복됨), Hermes는 세션·모델·청구 경로 키로 덮어쓰기 |
| 토큰 기준 통일 | 출처마다 다른 기준을 "캐시 뺀 새 입력 / 캐시 읽기 / 캐시 쓰기 / 출력(추론 포함)"으로 맞춘다 |
| 한도 % | 공식 사용량을 읽기 전용으로 조회. 로그인 토큰을 **갱신하지 않는다**(CLI 로그인이 풀리지 않게). 만료면 "확인 불가"와 마지막 값 |
| 계정 묶음 | Hermes 사용분을 청구 경로(anthropic·openai-codex)로 구독 계정에 연결해 "계정마다 CLI와 Hermes에서 얼마나 썼나"를 보여 준다 |
| 화면 | 프레임워크·외부 요청 없는 HTML 1개. 1분마다 `data.json`을 다시 읽고, 휴대폰 폭·어두운 모드 지원 |

## 측정값 (NAS, 2026-11)

| 항목 | 결과 |
|---|---|
| 처음 전체 읽기 (Codex 기록 1.5GB, 130파일 + Claude + Hermes) | 약 1.0~1.2초, 최대 19MB |
| 평소 5분 수집 (기록 이어 읽기) | 최대 0.07초, 10MB |
| 공식 한도 조회 포함 수집 | 약 1.3초(네트워크 대기), 23MB |
| `status` | 0.01초 |
| 실행 파일 | 약 7MB (순수 Go SQLite 포함) |

## 실제 사용

```bash
go build -trimpath -ldflags "-s -w" -o bin/tokennori ./cmd/tokennori
bin/tokennori collect           # ~/.codex*, ~/.claude*, ~/.hermes 를 자동으로 찾는다
bin/tokennori status            # 터미널 표
deploy/install.sh               # 5분 사용자 타이머 설치 (해제: --uninstall, DB는 남음)
```

설정은 선택이다 (`~/.config/tokennori/config.json`, 아래는 가짜 값):

```json
{
  "timezone": "Asia/Seoul",
  "web_dir": "/var/www/tokennori",
  "codex":  [{"home": "~/.codex", "name": "계정 A"}, {"home": "~/.codex-b", "name": "계정 B"}],
  "claude": [{"home": "~/.claude", "name": "계정 C"}],
  "hermes": [{"home": "~/.hermes", "name": "Hermes", "providers": {"anthropic": "계정 C", "openai-codex": "계정 B"}}],
  "official_limits": true
}
```

- DB: `~/.local/share/tokennori/tokennori.db` (권한 600)
- 공식 한도 조회를 끄려면 `"official_limits": false`
- 비공개 주소로 여는 방법(nginx 허용 목록·인증서·Tailscale DNS): [docs/DEPLOY.md](docs/DEPLOY.md)

## 개인정보와 보안

- 로컬 기록·로그인 파일은 읽기만 한다. 공식 한도 조회 때만 로그인 토큰을 그 회사 주소로 보낸다(주소 고정, 응답 1MB 제한, 토큰·이메일은 로그·DB에 남기지 않음).
- 웹 화면은 허용 목록(Tailscale·LAN) 밖에서 403. 저장소의 테스트·데모·문서는 가짜 계정·가짜 모델 이름만 쓴다.
- 커밋 직전·자동 검사에서 gitleaks(토큰·실제 이메일 규칙)로 비밀값을 막는다.

## 만든 방식

- 작업 하나 = Issue 하나 = PR 하나. 자체 호스팅 Forgejo에서 진행하고, 이 저장소는 내부 정보를 지운 공개 사본이다(본문의 `#번호`는 비공개 저장소 기준).
- AI 에이전트(Hermes)가 계획·검토·검증을 맡고, 큰 구현은 Codex에 명세를 넘겨 맡겼다. 사람(저장소 주인)은 MVP마다 결과를 확인했다.
- 자동 검사: gofmt·vet·테스트(가짜 데이터만)·gitleaks를 도커 격리 실행기에서 돌리고, 통과해야만 병합한다.
- 진행 기록: [docs/PLAN.md](docs/PLAN.md), [docs/STATUS.md](docs/STATUS.md)

## 한계

- 공식 사용량 주소는 공개 약속된 API가 아니라 바뀔 수 있다. 실패하면 마지막 값과 경고를 보여 준다.
- NAS 밖(다른 PC, 웹)에서 쓴 토큰은 모델별 표에 안 보인다. 한도 %에는 포함된다.
- Codex 보관 기록(`archived_sessions/`, `.jsonl.zst`)은 아직 읽지 않는다.

## 개발

```bash
git config core.hooksPath .githooks   # 커밋 직전 비밀값 검사 (gitleaks 필요)
gofmt -l . && go vet ./... && go test ./...
```

외부 모듈은 SQLite(`modernc.org/sqlite`, 순수 Go) 하나다. 라이선스: [MIT](LICENSE)
