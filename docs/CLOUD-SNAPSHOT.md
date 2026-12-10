# 클라우드 대시보드

NAS 수집기 → PostgreSQL 쓰기 전용 계정 → 최신 집계 1건 ← 보호된 Vercel 조회 화면(프로젝트 1개)

- 수집기는 DB 주소가 있을 때만 전송한다. systemd는 `LoadCredential`로 `database`(쓰기 전용 계정의 PostgreSQL 주소)와 `pseudonym`(가명 키)을 전달한다. systemd 밖에서는 `TOKENNORI_CLOUD_DATABASE_URL`과 `TOKENNORI_CLOUD_PSEUDONYM_KEY`를 사용한다. 주소는 `sslmode=verify-full`(서버 인증서 검증)이어야 하고 아니면 접속하지 않는다.
- 기본은 계정·프로젝트·모델을 가명으로 전송한다. 설정 `"cloud_real_names": true`이면 설정에 적은 이름 그대로 보낸다(스냅샷 `named: true`, 실명은 짧은 일반 글자만 허용). 원본 로그와 경로, 로그인 정보, 푸시 키는 전송하지 않는다. 로컬 수집과 푸시가 먼저 실행되고, 클라우드 저장은 최대 10초 동안 한 번 시도한다(무료 DB가 잠들었다 깨어나는 시간 포함). 실패하면 다음 수집 때 다시 갱신한다.
- 수집기는 저장 전에 집계를 검증하고 허용된 항목만 다시 만들어 저장한다(`cloud.Save`). 같은 시각·같은 내용의 재전송은 받아들이고, 늦게 도착한 과거 집계와 같은 시각의 다른 내용은 DB 함수가 거부한다.
- 쓰기 계정은 `tokennori_io.put_snapshot` 실행만, 조회 계정은 테이블 읽기만 허용한다. 테이블과 권한은 `internal/cloud/postgres.go`와 `internal/cloud/write_role.sql`을 관리 계정에서 먼저 적용한다. 수집기 계정을 새로 만들 때는 `tokennori_writer` 권한을 받는 별도 로그인 계정으로 만든다.
- Vercel 프로젝트는 하나다(`deploy/vercel`). 조회만 하고 쓰기 경로가 없다. **운영을 포함한 모든 배포 주소에 접근 보호**가 필요하며, 보호 여부를 검증하기 전에는 실제 데이터에 연결하지 않는다. 토큰노리 자체 로그인은 없다.
- 업로드 사본은 `deploy/vercel/build.sh <폴더>`로 만든다. 아이콘·매니페스트·`favicon.ico`는 사본의 `public/`에서 정적으로 제공하고(소스 파일은 정적 주소로 열리지 않음), 화면 `index.html`도 `public/`의 정적 파일이고(Vercel이 사이트 아이콘·미리보기를 찾을 수 있음, 보안 헤더는 `vercel.json`), 데이터(`/api/dashboard`)만 함수가 처리한다. Go 래퍼가 함수 모듈 이름 `handler`를 요구해 사본에서만 모듈 이름과 내부 import 접두사를 바꾼다.
- 배포는 GitHub Actions(`.github/workflows/ci.yml`의 `vercel` 작업)가 `main` 병합 뒤 검사가 통과하면 한다. 저장소는 Vercel 프로젝트에 연결돼 있지만 Vercel 자체 빌드는 루트 `vercel.json`(`git.deploymentEnabled: false`)으로 끈다. 업로드 사본을 저장소 안(`_vercel/`)에 만들어 배포에 커밋 정보가 남는다. 저장소 시크릿 `VERCEL_TOKEN`·`VERCEL_ORG_ID`·`VERCEL_PROJECT_ID`가 필요하다. 화면의 DB 주소는 Vercel 프로젝트의 Production 환경 변수 `TOKENNORI_DATABASE_URL`(조회 계정)로만 둔다.
- 공개 데모는 `tokennori demo --static`이 만든 가짜 데이터 화면을 GitHub Pages에 올린다(`ci.yml`의 `pages` 작업). 기준 시각을 데이터 생성 시각으로 고정하고 새로 고침·알림·설치를 끈다.

## 이전 1단계 집계 계약 (회귀 테스트로 유지)

아래는 지금 배포에 사용하는 계약이 아니라, `internal/cloudsnapshot`에 남긴 초기 검증 기록이다.

운영 수집·SQLite·푸시는 바꾸지 않는다. 이 단계는 가짜 데이터로 Go HTTP 핸들러와 조회용 저장을 검증한다. 클라우드에 배포하거나 운영 자료를 업로드하는 코드 경로는 아직 없다.

## 데이터와 동작

- `POST /api/snapshot`: 전송 전용 인증 후 스냅샷을 검증한다. `GET /api/snapshot`: 신뢰할 수 있는 서버 측 세션 검증을 통과한 사용자에게만 마지막 스냅샷을 돌려준다. 주소는 연결 시 정할 경로이며 현재 운영에 등록되지 않았다.
- 허용 데이터: 버전, 수집 시각(Unix 초), 스냅샷 안의 계정 순번, 오늘/7일/30일 계정별·도구별 토큰 합계, 제공사가 보여준 한도 관측값·관측 시각·초기화 시각. 계정 순번은 여러 스냅샷 사이의 고정 ID가 아니다.
- 계정 이름, 원본 로그, 프로젝트와 모델 이름, 오류 문구, 로그인 정보, 푸시 키는 보내지 않는다. 기존 `data.json`을 통째로 저장하지 않는다.
- 단일 수집기 기준으로 최신 한 건만 저장한다. 같은 시각·같은 내용의 재전송과 늦게 도착한 과거 자료는 무시한다. 최신과 같은 시각에 내용이 다르면 409를 반환한다. 모든 응답은 캐시하지 않는다.
- 이 계약은 기존 대시보드의 전체 응답과 호환되지 않는다. 모델·프로젝트 상세, 한도 상태 안내, 개별 한도 이력과 기존 푸시는 범위 밖이다. 다음 단계에서 화면에 추가로 필요한 항목은 따로 검토하고, 현재 시각과 마지막 수집/한도 관측 시각을 혼동하지 않도록 표시한다.

## 로컬 검증

`GOPROXY=off go test ./internal/cloudsnapshot`은 합성 대시보드만 입력으로 사용한다. 임시 SQLite 파일을 닫고 다시 열어서 인증된 조회가 가능한지 확인한다. 테스트의 가짜 세션 검사는 운영 로그인 구현이 아니다. Vercel 라우팅·로그인·관리형 Postgres 연결은 이 단계에 포함되지 않는다.

## GitHub 전환 체크포인트

로컬 검증이 끝나고 처음으로 코드를 올리기 전에 기존 비공개 GitHub 저장소를 재사용할지, 새 비공개 저장소를 만들지 결정한다. 기존 GitHub 사본은 정제된 이력이므로 Forgejo 원본 이력을 그대로 푸시하지 않는다. 검토한 변경만 대상 GitHub `main`을 바탕으로 옮기고, 결제 설정과 한도 초과 차단을 확인한 뒤 테스트 PR에서 해당 커밋의 Actions 결과를 확인한다. 이 과정에서 Forgejo 운영 설정과 Vercel 연결은 바꾸지 않는다.
