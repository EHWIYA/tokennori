package main

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
)

type fakeDelivery struct {
	fail     bool
	messages map[string][]push.Message
}

func (f *fakeDelivery) Send(s push.Subscription, m push.Message, _ time.Time) (int, error) {
	if f.fail && s.Endpoint == "b" {
		return 503, errors.New("시험 실패")
	}
	f.messages[s.Endpoint] = append(f.messages[s.Endpoint], m)
	return 201, nil
}
func TestQuietSummary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fake.db")
	open := func() *store.Store {
		s, e := store.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := open()
	for _, id := range []string{"a", "b"} {
		if err := s.PutPushSub(store.PushSub{Endpoint: id}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 1, 1, 22, 55, 0, 0, time.UTC) // 서울 07:55
	d := web.Data{Timezone: "Asia/Seoul"}
	for _, key := range []string{"x", "y", "resolved", "old"} {
		d.Failures = append(d.Failures, web.LookupFailure{Account: key, Key: key, Message: "조회 제한", Since: now.Unix(), At: now.Unix()})
	}
	f := &fakeDelivery{messages: map[string][]push.Message{}}
	call := func() { notify(s, f, d, config.Config{}, now, io.Discard) }
	call()
	if len(f.messages) != 0 {
		t.Fatal("야간 전송")
	}
	d.Accounts = []*web.Account{{Name: "계정 A", Limits: []web.Limit{{Used: 99, Minutes: 300, Observed: now.Unix(), Resets: now.Unix() + 3600}}}}
	call()
	if len(f.messages["a"]) != 1 {
		t.Fatal("위험 알림 지연")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	now = now.Add(5 * time.Minute)
	d.Failures = d.Failures[:3]
	d.Failures[2].At -= 3600
	f.fail = true
	call()
	f.fail = false
	call()
	call()
	for _, id := range []string{"a", "b"} {
		ms := f.messages[id]
		if len(ms) != 2 || ms[1].Title != "밤사이 알림 2건" {
			t.Fatalf("%s: %+v", id, ms)
		}
	}
	d.Failures = nil
	call()
	d.Failures = []web.LookupFailure{{Account: "x", Key: "x", Since: now.Unix(), At: now.Unix(), Message: "조회 제한"}}
	call()
	if len(f.messages["a"]) != 3 {
		t.Fatal("회복 뒤 재발 알림 누락")
	}
}
