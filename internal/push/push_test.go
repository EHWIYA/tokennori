package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/testhttp"
)

func dec(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// RFC 8291 5장 예시를 그대로 재현해야 한다.
func TestEncryptRFC8291(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(dec(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt(dec(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"), dec(t, "BTBZMqHH6r4Tts7J_aSIgg"), []byte("When I grow up, I want to be a watermelon"), as, dec(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if base64.RawURLEncoding.EncodeToString(got) != want {
		t.Fatalf("RFC 예시와 다름:\n%s", base64.RawURLEncoding.EncodeToString(got))
	}
}

// decrypt는 받는 쪽(휴대폰) 처리를 RFC대로 따로 구현해 왕복을 확인한다.
func decrypt(t *testing.T, ua *ecdh.PrivateKey, auth, body []byte) []byte {
	t.Helper()
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != 4096 || idlen != 65 {
		t.Fatalf("머리 %d %d", rs, idlen)
	}
	asPub, err := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	if err != nil {
		t.Fatal(err)
	}
	secret, err := ua.ECDH(asPub)
	if err != nil {
		t.Fatal(err)
	}
	ikm, _ := hkdf.Key(sha256.New, secret, auth, "WebPush: info\x00"+string(ua.PublicKey().Bytes())+string(asPub.Bytes()), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain[len(plain)-1] != 2 {
		t.Fatal("마지막 표시 없음")
	}
	return plain[:len(plain)-1]
}

func TestSendRoundTrip(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(nil)
	auth := make([]byte, 16)
	key, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "vapid.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	var header http.Header
	client := testhttp.Client(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		header = r.Header.Clone()
		w.WriteHeader(http.StatusCreated)
	}))

	s := Sender{Key: key, Client: client, Allow: func(string) bool { return true }}
	sub := Subscription{Endpoint: "https://push.example/send/abc", P256dh: base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(auth), Origin: "https://tokennori.example.com"}
	now := time.Unix(1_800_000_000, 0)
	status, err := s.Send(sub, Message{Title: "제목", Body: "본문", Tag: "t"}, now)
	if err != nil || status != http.StatusCreated {
		t.Fatal(status, err)
	}
	var m Message
	if err = json.Unmarshal(decrypt(t, ua, auth, got), &m); err != nil || m.Title != "제목" || m.Body != "본문" || m.Tag != "t" {
		t.Fatalf("%+v %v", m, err)
	}
	if header.Get("Content-Encoding") != "aes128gcm" || header.Get("TTL") == "" || header.Get("Urgency") != "high" {
		t.Fatalf("머리: %v", header)
	}
	// VAPID: vapid t=<JWT>, k=<공개 키>, 서명은 그 공개 키로 검증되고 aud·sub·exp가 맞아야 한다.
	auth2 := header.Get("Authorization")
	if !strings.HasPrefix(auth2, "vapid t=") || !strings.Contains(auth2, ", k="+PublicKey(key)) {
		t.Fatal(auth2)
	}
	jwt := strings.TrimPrefix(strings.Split(auth2, ", k=")[0], "vapid t=")
	parts := strings.Split(jwt, ".")
	sig := dec(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(&key.PublicKey, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("서명 검증 실패")
	}
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	json.Unmarshal(dec(t, parts[1]), &claims)
	if claims.Aud != "https://push.example" || claims.Sub != "https://tokennori.example.com" || claims.Exp <= now.Unix() || claims.Exp > now.Unix()+24*3600 {
		t.Fatalf("%+v", claims)
	}
}

func TestKeyPersists(t *testing.T) {
	p := filepath.Join(t.TempDir(), "vapid.json")
	a, err := LoadOrCreateKey(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateKey(p)
	if err != nil || PublicKey(a) != PublicKey(b) || len(dec(t, PublicKey(a))) != 65 {
		t.Fatal("키가 바뀜", err)
	}
	if k, err := LoadKey(filepath.Join(t.TempDir(), "none.json")); k != nil || err != nil {
		t.Fatal("없는 키는 nil", err)
	}
}

func TestAllowedEndpoint(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/x":              true,
		"https://web.push.apple.com/abc":                     true,
		"https://updates.push.services.mozilla.com/wpush/v2": true,
		"https://wns2-par02p.notify.windows.com/w/?token=1":  true,
		"http://fcm.googleapis.com/fcm/send/x":               false, // https만
		"https://evilfcm.googleapis.com.example/x":           false,
		"https://push.apple.com.evil.example/x":              false,
		"https://127.0.0.1/x":                                false,
		"https://fcm.googleapis.com:8443/x":                  false, // 다른 포트 금지
		"not a url":                                          false,
	} {
		if AllowedEndpoint(raw) != ok {
			t.Errorf("%s → %v 기대", raw, ok)
		}
	}
}

func TestRefuseUnknownEndpoint(t *testing.T) {
	key, _ := LoadOrCreateKey(filepath.Join(t.TempDir(), "k.json"))
	s := Sender{Key: key}
	if _, err := s.Send(Subscription{Endpoint: "https://127.0.0.1/x", P256dh: "x", Auth: "y"}, Message{}, time.Now()); err == nil {
		t.Fatal("허용 밖 주소로 보냄")
	}
}

func TestDecide(t *testing.T) {
	now := int64(1_800_000_000)
	p := func(v float64) *float64 { return &v }
	week := Limit{Minutes: 10080, Resets: now + 86400, Observed: now - 60}
	five := Limit{Minutes: 300, Resets: now + 3600, Observed: now - 60}
	for _, tc := range []struct {
		name  string
		l     Limit
		prev  *Sent
		send  bool
		level int
	}{
		{"주간 여유", with(week, 40, p(70), "ok"), nil, false, 0},
		{"주간 빠름 첫 알림", with(week, 49, p(88), "fast"), nil, true, 1},
		{"주간 같은 기간 빠름 다시 안 보냄", with(week, 52, p(89), "fast"), &Sent{week.Resets + 30, 1}, false, 0},
		{"주간 빠름 → 위험은 보냄", with(week, 60, p(105), "danger"), &Sent{week.Resets, 1}, true, 2},
		{"주간 위험 뒤 빠름으로 내려가도 안 보냄", with(week, 60, p(90), "fast"), &Sent{week.Resets, 2}, false, 0},
		{"새 기간이면 다시 보냄", with(week, 49, p(88), "fast"), &Sent{week.Resets - 7*86400, 2}, true, 1},
		{"주간 빠름·위험 동시면 위험 한 번", with(week, 49, p(103), "danger"), nil, true, 2},
		{"5시간은 예상으로 안 보냄", with(five, 60, p(140), "danger"), nil, false, 0},
		{"5시간 90% 넘으면 보냄", with(five, 91, p(120), "danger"), nil, true, 2},
		{"5시간 같은 기간 다시 안 보냄", with(five, 95, p(120), "danger"), &Sent{five.Resets, 2}, false, 0},
		{"초기화 지난 값은 안 보냄", with(Limit{Minutes: 300, Resets: now - 1, Observed: now - 600}, 95, nil, "reset"), nil, false, 0},
		{"30분 넘은 값은 안 보냄", with(Limit{Minutes: 300, Resets: now + 3600, Observed: now - 1900}, 95, nil, "danger"), nil, false, 0},
	} {
		send, level := Decide(tc.l, tc.prev, now)
		if send != tc.send || level != tc.level {
			t.Errorf("%s: 보냄 %v 단계 %d", tc.name, send, level)
		}
	}
}

func TestExpire(t *testing.T) {
	now := int64(1_800_000_000)
	p := func(v float64) *float64 { return &v }
	l := Limit{Key: "k", Account: "계정 B", Kind: "주간", Minutes: 10080, Used: 45, Resets: now + 56*60, Observed: now - 60, Expiring: true, Leftover: p(50)}
	if !DecideExpire(l, nil, now) {
		t.Fatal("첫 알림")
	}
	if DecideExpire(l, &Sent{l.Resets + 20, 1}, now) {
		t.Fatal("같은 기간 다시 보냄")
	}
	if !DecideExpire(l, &Sent{l.Resets - 7*86400, 1}, now) {
		t.Fatal("새 기간은 보냄")
	}
	stale := l
	stale.Observed = now - 1900
	notExp := l
	notExp.Expiring = false
	if DecideExpire(stale, nil, now) || DecideExpire(notExp, nil, now) {
		t.Fatal("오래된 값·해당 없음")
	}
	m := ExpireText(l, now)
	if m.Title != "계정 B 주간 한도 곧 사라짐" || m.Body != "이 속도면 약 50% 남은 채 초기화 · 초기화까지 56분 · 지금 몰아 쓰기 좋아요" || m.Tag != "k|expire" {
		t.Fatalf("%+v", m)
	}
}

func with(l Limit, used float64, proj *float64, pace string) Limit {
	l.Used, l.Projected, l.Pace = used, proj, pace
	return l
}

func TestMessageText(t *testing.T) {
	now := int64(1_800_000_000)
	p := 103.0
	m := Text(Limit{Account: "계정 A", Kind: "주간", Minutes: 10080, Used: 49, Projected: &p, Resets: now + 2*86400 + 3*3600, Key: "k"}, 2, now)
	if m.Title != "계정 A 주간 한도 위험" || m.Body != "지금 49% · 이 속도면 초기화 때 103% · 초기화까지 2일 3시간" || m.Tag != "k" {
		t.Fatalf("%+v", m)
	}
	m = Text(Limit{Account: "계정 C", Kind: "5시간", Minutes: 300, Used: 92, Resets: now + 99*60, Key: "c"}, 2, now)
	if m.Title != "계정 C 5시간 한도 92%" || m.Body != "초기화까지 1시간 39분 · 다른 계정으로 옮길 때예요" {
		t.Fatalf("%+v", m)
	}
}
