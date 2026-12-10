# 배포 (NAS, 비공개 주소)

실제 화면은 Tailscale과 집 LAN에서만 연다. 아래 예시의 주소·IP는 이 NAS 기준이며, 다른 환경에서는 바꿔 쓴다.

## 구성

| 단계 | 내용 |
|---|---|
| 수집 | 사용자 타이머 `tokennori-collect.timer`가 5분마다 `tokennori collect --quiet` 실행 (`deploy/install.sh`) |
| 화면 파일 | 설정 `web_dir`(예: `/var/www/tokennori`)에 `index.html`·`data.json`을 만든다. 상주 프로그램 없음 |
| 웹 서버 | 기존 nginx가 정적 파일로 제공. 허용 주소만 열고 나머지는 403 ([nginx 예시](../deploy/nginx/tokennori.conf.example)) |
| 이름 찾기 | Tailscale 기기: Split DNS(`<도메인>` → NAS dnsmasq)에서 Tailscale IP로 답함. 공개 DNS 레코드는 인증서 발급용 |
| 인증서 | Let's Encrypt (`certbot --nginx`), 기존 인증서와 같은 자동 갱신 |
| 알림(선택) | 설정 `"push": true`. 수집이 한도를 보고 휴대폰 웹 푸시를 보낸다. 구독은 `/push/` → `127.0.0.1:48720` 소켓, 요청이 올 때만 수신기가 켜지고 2분 뒤 꺼짐 |

## 처음 설정 순서

1. 설정 파일 `~/.config/tokennori/config.json`에 `"web_dir": "/var/www/tokennori"`를 넣는다.
2. 웹 폴더: `sudo install -d -o $USER -g $USER -m 755 /var/www/tokennori`
3. 타이머: `deploy/install.sh` (해제는 `--uninstall`)
4. nginx: 예시를 `/etc/nginx/sites-available/`에 두고 `sites-enabled`에 연결 → `sudo nginx -t && sudo systemctl reload nginx`
5. Tailscale 내부 DNS: dnsmasq 설정에 `address=/<주소>/<Tailscale IP>` 추가 후 dnsmasq 재시작
6. 공개 DNS: 인증서 발급용 레코드(CNAME → 공인 주소) 추가
7. 인증서: `sudo certbot --nginx -d <주소>`. certbot이 넣은 `listen 443 ssl;`은 허용 주소별 listen으로 바꾼다 → https와 허용 목록 동작 확인

## 알림 켜기 (선택)

휴대폰 알림은 구글(안드로이드)·애플(아이폰)·모질라 푸시 서버를 거친다. 내용은 휴대폰만 풀 수 있게 암호화된다(RFC 8291).

1. 설정에 `"push": true`를 넣는다. 다음 수집 때 서명 키 `~/.local/share/tokennori/push-vapid.json`(권한 600)이 생기고 화면에 '알림 켜기'가 보인다.
2. `deploy/install.sh`를 다시 실행한다 → `tokennori-push.socket`이 켜진다.
3. nginx 예시의 `location /push/` 블록을 넣고 `sudo nginx -t && sudo systemctl reload nginx`
4. 휴대폰에서 화면을 홈 화면에 추가해 연 뒤 '알림 켜기' → 허용 → 시험 알림 확인. 아이폰은 홈 화면 앱(iOS 16.4 이상)에서만 된다.

알림 기준: 하루 이상 한도(주간)는 상태가 빠름·위험이 될 때, 짧은 한도(5시간)는 90%를 넘을 때. 기간마다 단계별 한 번만 보낸다.

## 확인

```bash
curl -s -o /dev/null -w '%{http_code}\n' https://<주소>/data.json   # Tailscale·LAN에서 200
```

- 허용 밖 주소에서는 403이어야 한다.
- 화면 위쪽에 "수집이 멈췄을 수 있어요"가 보이면 `systemctl --user status tokennori-collect.timer`를 확인한다.

## 되돌리기

- 타이머: `deploy/install.sh --uninstall` (DB는 남는다)
- 알림: 설정에서 `push`를 지우고 `deploy/install.sh` 재실행, nginx의 `/push/` 블록 삭제. 서명 키 파일은 지워도 된다(다시 켜면 휴대폰에서 다시 구독)
- nginx: `sites-enabled`의 연결을 지우고 다시 불러오기. 인증서는 `sudo certbot delete --cert-name <주소>`
- dnsmasq·공개 DNS: 추가한 줄·레코드를 지운다
