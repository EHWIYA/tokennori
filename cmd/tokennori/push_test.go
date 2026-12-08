package main

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/testhttp"
	"github.com/EHWIYA/tokennori/internal/web"
)

func TestNotify(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Unix(1_800_000_000, 0)
	c := config.Config{Timezone: "UTC", Codex: []config.Account{{ID: "a", Name: "계정 A"}}}
	put := func(used float64, observed time.Time) {
		tx, _ := s.DB.Begin()
		// 주간 한도의 4/7이 지났고 60% 사용 → 이 속도면 105% → 위험
		if _, err := store.PutLimit(tx, store.Limit{Source: "codex", Account: "a", ID: "codex", Window: "primary", Minutes: 10080, Used: used, ResetsAt: now.Add(72 * time.Hour).Unix(), ObservedAt: observed.Unix()}); err != nil {
			t.Fatal(err)
		}
		tx.Commit()
	}
	put(60, now)
	var hits, gone atomic.Int32
	client := testhttp.Client(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			gone.Add(1)
			w.WriteHeader(http.StatusGone)
			return
		}
		hits.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))

	key, err := push.LoadOrCreateKey(filepath.Join(dir, "vapid.json"))
	if err != nil {
		t.Fatal(err)
	}
	sender := push.Sender{Key: key, Client: client, Allow: func(string) bool { return true }}
	ua, _ := ecdh.P256().GenerateKey(nil)
	sub := store.PushSub{P256dh: base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(make([]byte, 16)), Origin: "https://x.example", CreatedAt: 1}
	build := func() web.Data {
		d, err := web.Build(s.DB, c, now)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	var errs bytes.Buffer
	// 구독이 없으면 아무것도 기록하지 않는다(나중에 켜도 지금 상태를 받게).
	notify(s, sender, build(), c, now, &errs)
	if _, _, ok, _ := s.PushSent("codex|a|codex|primary"); ok {
		t.Fatal("구독 없이 기록함")
	}
	sub.Endpoint = "https://push.example/ok"
	s.PutPushSub(sub)
	sub.Endpoint = "https://push.example/gone"
	sub.CreatedAt = 2
	s.PutPushSub(sub)
	notify(s, sender, build(), c, now, &errs)
	if hits.Load() != 1 || gone.Load() != 1 {
		t.Fatalf("보냄 %d, 끝난 구독 %d", hits.Load(), gone.Load())
	}
	if _, lv, ok, _ := s.PushSent("codex|a|codex|primary"); !ok || lv != 2 {
		t.Fatal("보낸 기록 없음", lv)
	}
	if subs, _ := s.PushSubs(); len(subs) != 1 {
		t.Fatal("끝난 구독(410)을 지우지 않음", len(subs))
	}
	// 같은 기간·같은 단계는 다시 보내지 않는다.
	put(65, now.Add(5*time.Minute))
	notify(s, sender, build(), c, now.Add(5*time.Minute), &errs)
	if hits.Load() != 1 {
		t.Fatal("같은 알림을 다시 보냄")
	}
	// 곧 사라질 한도: 10시간 뒤 초기화인데 20%만 씀 → '곧 사라짐' 한 번
	later := now.Add(5 * time.Minute)
	tx, _ := s.DB.Begin()
	if _, err := store.PutLimit(tx, store.Limit{Source: "codex", Account: "b", ID: "codex", Window: "primary", Minutes: 10080, Used: 20, ResetsAt: later.Add(10 * time.Hour).Unix(), ObservedAt: later.Unix()}); err != nil {
		t.Fatal(err)
	}
	tx.Commit()
	notify(s, sender, build(), c, later, &errs)
	notify(s, sender, build(), c, later, &errs)
	if hits.Load() != 2 {
		t.Fatalf("곧 사라짐 알림 %d번(1번이어야 함)", hits.Load()-1)
	}
	if _, _, ok, _ := s.PushSent("codex|b|codex|primary|expire"); !ok {
		t.Fatal("곧 사라짐 기록 없음")
	}
}
