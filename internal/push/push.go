// 패키지 push는 휴대폰 웹 푸시 알림을 만든다.
//
// 표준: RFC 8291(메시지 암호화, aes128gcm), RFC 8292(VAPID 서명), RFC 8030(전송).
// 내용은 받는 휴대폰만 풀 수 있게 암호화하고, 푸시 서버(구글·애플 등)는 보낸 시각 정도만 안다.
package push

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var b64 = base64.RawURLEncoding

// LoadKey는 저장된 VAPID 비밀 키를 읽는다. 파일이 없으면 nil이다.
func LoadKey(path string) (*ecdsa.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f struct {
		Private string `json:"private_key"`
	}
	if err = json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("알림 키 해석: %w", err)
	}
	raw, err := b64.DecodeString(f.Private)
	if err != nil {
		return nil, fmt.Errorf("알림 키 해석: %w", err)
	}
	return ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
}

// LoadOrCreateKey는 키가 없으면 한 번 만들어 본인만 읽게(600) 저장한다.
func LoadOrCreateKey(path string) (*ecdsa.PrivateKey, error) {
	if k, err := LoadKey(path); k != nil || err != nil {
		return k, err
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	raw, err := k.Bytes()
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(map[string]string{"private_key": b64.EncodeToString(raw)})
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return LoadKey(path) // 다른 실행이 먼저 만들었다
	}
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	return k, nil
}

// PublicKey는 브라우저 구독에 넣는 공개 키(압축 안 한 65바이트, base64url)다.
func PublicKey(k *ecdsa.PrivateKey) string {
	b, err := k.PublicKey.Bytes()
	if err != nil {
		return ""
	}
	return b64.EncodeToString(b)
}

// 알려진 푸시 서버만 허용한다. 다른 주소로 보내게 만드는 구독(내부망 공격 등)을 막는다.
var allowedHosts = []string{"fcm.googleapis.com", "updates.push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"}

// AllowedEndpoint는 https이고 기본 포트이며 알려진 푸시 서버 주소인지 본다.
func AllowedEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Port() != "" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range allowedHosts {
		if strings.HasPrefix(h, ".") && strings.HasSuffix(host, h) && len(host) > len(h) || host == h {
			return true
		}
	}
	return false
}

// Subscription은 브라우저가 알려 준 받을 곳이다. Origin은 구독한 화면 주소(VAPID 연락처로 쓴다).
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
	Origin   string `json:"origin"`
}

// Message는 서비스 워커가 알림으로 띄우는 내용이다. Tag가 같으면 새 알림이 앞 알림을 바꾼다.
type Message struct {
	UrgentUntil *[]int64 `json:"urgent_until,omitempty"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	Tag         string   `json:"tag"`
}

const recordSize = 4096

// encrypt는 RFC 8291 aes128gcm 본문(머리 86바이트 + 암호문)을 만든다.
func encrypt(uaPublic, authSecret, plaintext []byte, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, fmt.Errorf("받는 쪽 키: %w", err)
	}
	if len(authSecret) != 16 || len(salt) != 16 {
		return nil, errors.New("인증 값 또는 salt 길이가 잘못됨")
	}
	secret, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := as.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, secret, authSecret, "WebPush: info\x00"+string(uaPublic)+string(asPublic), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	if len(plaintext)+1+16 > recordSize-86 {
		return nil, errors.New("알림 내용이 너무 김")
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.Write(salt)
	binary.Write(&out, binary.BigEndian, uint32(recordSize))
	out.WriteByte(byte(len(asPublic)))
	out.Write(asPublic)
	out.Write(gcm.Seal(nil, nonce, append(append([]byte{}, plaintext...), 0x02), nil)) // 0x02 = 마지막 기록 표시
	return out.Bytes(), nil
}

// vapid는 푸시 서버에 보낼 Authorization 값(ES256 JWT + 공개 키)을 만든다.
func vapid(k *ecdsa.PrivateKey, endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	head := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": subject})
	signing := head + "." + b64.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, k, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + b64.EncodeToString(sig) + ", k=" + PublicKey(k), nil
}

// Sender는 구독 하나에 알림 하나를 보낸다.
type Sender struct {
	Key    *ecdsa.PrivateKey
	Client *http.Client
	// Allow는 보낼 주소 검사다. 비우면 AllowedEndpoint(테스트에서만 바꾼다).
	Allow func(string) bool
}

// Send는 푸시 서버 응답 코드를 돌려준다. 404·410이면 구독이 끝난 것이라 지워야 한다.
func (s Sender) Send(sub Subscription, m Message, now time.Time) (int, error) {
	allow := s.Allow
	if allow == nil {
		allow = AllowedEndpoint
	}
	if !allow(sub.Endpoint) {
		return 0, errors.New("허용하지 않은 푸시 주소")
	}
	ua, err := b64.DecodeString(strings.TrimRight(sub.P256dh, "="))
	if err != nil {
		return 0, fmt.Errorf("구독 키: %w", err)
	}
	auth, err := b64.DecodeString(strings.TrimRight(sub.Auth, "="))
	if err != nil {
		return 0, fmt.Errorf("구독 인증 값: %w", err)
	}
	plain, _ := json.Marshal(m)
	// 한도가 아주 많으면 배지만 생략한다. 워커가 화면 데이터에서 다시 읽을 수 있다.
	if len(plain)+1+16 > recordSize-86 && m.UrgentUntil != nil {
		m.UrgentUntil = nil
		plain, _ = json.Marshal(m)
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return 0, err
	}
	salt := make([]byte, 16)
	if _, err = rand.Read(salt); err != nil {
		return 0, err
	}
	body, err := encrypt(ua, auth, plain, as, salt)
	if err != nil {
		return 0, err
	}
	subject := "mailto:tokennori@localhost"
	if strings.HasPrefix(sub.Origin, "https://") {
		subject = sub.Origin
	}
	authz, err := vapid(s.Key, sub.Endpoint, subject, now)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequest(http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "86400") // 하루 안에 휴대폰이 켜지면 받는다
	req.Header.Set("Urgency", "high")
	req.Header.Set("Authorization", authz)
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 64*1024))
	if res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("푸시 서버 응답 %d", res.StatusCode)
	}
	return res.StatusCode, nil
}
