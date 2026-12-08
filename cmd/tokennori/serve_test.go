package main

import (
	"crypto/ecdh"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/testhttp"
)

func TestPushServe(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var hits atomic.Int32
	client := testhttp.Client(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))

	key, _ := push.LoadOrCreateKey(filepath.Join(dir, "k.json"))
	h := &pushHandler{store: s, sender: &push.Sender{Key: key, Client: client, Allow: func(string) bool { return true }}, allow: push.AllowedEndpoint}
	ua, _ := ecdh.P256().GenerateKey(nil)
	p256 := base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes())
	auth := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	good := `{"endpoint":"https://fcm.googleapis.com/fcm/send/abc","keys":{"p256dh":"` + p256 + `","auth":"` + auth + `"}}`
	call := func(method, path, origin, body string) int {
		r := httptest.NewRequest(method, "https://tk.example"+path, strings.NewReader(body))
		r.Host = "tk.example"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, tc := range []struct {
		name               string
		method, path, orig string
		body               string
		want               int
	}{
		{"다른 사이트에서 온 요청", "POST", "/push/subscribe", "https://evil.example", good, 403},
		{"Origin 없음", "POST", "/push/subscribe", "", good, 403},
		{"GET은 안 됨", "GET", "/push/subscribe", "https://tk.example", "", 405},
		{"모르는 주소", "POST", "/push/nope", "https://tk.example", good, 404},
		{"깨진 JSON", "POST", "/push/subscribe", "https://tk.example", "{", 400},
		{"푸시 서버가 아닌 주소", "POST", "/push/subscribe", "https://tk.example", strings.Replace(good, "fcm.googleapis.com", "127.0.0.1", 1), 400},
		{"키 길이가 틀림", "POST", "/push/subscribe", "https://tk.example", strings.Replace(good, p256, "AAAA", 1), 400},
		{"너무 큰 본문", "POST", "/push/subscribe", "https://tk.example", good + strings.Repeat(" ", 9000), 413},
		{"정상 구독", "POST", "/push/subscribe", "https://tk.example", good, 204},
	} {
		if got := call(tc.method, tc.path, tc.orig, tc.body); got != tc.want {
			t.Errorf("%s: %d (기대 %d)", tc.name, got, tc.want)
		}
	}
	subs, _ := s.PushSubs()
	if len(subs) != 1 || subs[0].Origin != "https://tk.example" || subs[0].P256dh != p256 {
		t.Fatalf("저장된 구독: %+v", subs)
	}
	ep := `{"endpoint":"https://fcm.googleapis.com/fcm/send/abc"}`
	if got := call("POST", "/push/test", "https://tk.example", `{"endpoint":"https://fcm.googleapis.com/fcm/send/other"}`); got != 404 {
		t.Fatalf("없는 구독에 시험 알림: %d", got)
	}
	if got := call("POST", "/push/test", "https://tk.example", ep); got != 204 || hits.Load() != 1 {
		t.Fatalf("시험 알림: %d, 보냄 %d", got, hits.Load())
	}
	if got := call("POST", "/push/unsubscribe", "https://tk.example", ep); got != 204 {
		t.Fatalf("해제: %d", got)
	}
	if subs, _ = s.PushSubs(); len(subs) != 0 {
		t.Fatal("해제 후 남음")
	}
	// 마지막 요청 시각을 남겨 한동안 요청이 없으면 꺼질 수 있게 한다.
	if time.Since(time.Unix(0, h.last.Load())) > time.Minute {
		t.Fatal("마지막 요청 시각을 남기지 않음")
	}
}
