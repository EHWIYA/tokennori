package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
)

func TestWeeklyDelivery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fake.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	for _, id := range []string{"a", "b"} {
		if err = s.PutPushSub(store.PushSub{Endpoint: id}); err != nil {
			t.Fatal(err)
		}
	}
	c := config.Config{Timezone: "Asia/Seoul", QuietHours: "23:00-10:00"}
	loc, _ := time.LoadLocation(c.Timezone)
	end := time.Date(2027, 1, 4, 0, 0, 0, 0, loc)
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i, offset := range []int{-8, -7, -1, 0} {
		_, err = store.PutUsage(tx, store.Usage{Key: string(rune('a' + i)), TS: end.AddDate(0, 0, offset).Unix(), Output: 5})
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, gap := range []int64{600, 601} {
		reset := end.Unix() - 10000 - int64(i)
		if err = store.ObservePeriod(tx, store.Limit{ID: string(rune('a' + i)), ResetsAt: reset, ObservedAt: reset - gap, Used: 100}); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	f := &fakeDelivery{messages: map[string][]push.Message{}}
	call := func(hour int) error {
		at := end.Add(time.Duration(hour) * time.Hour)
		valid := web.Limit{Source: "codex", Minutes: 10080, Observed: at.Unix(), Resets: at.Unix() + 86400}
		stale := valid
		stale.Resets--
		stale.Observed -= 1801
		d := web.Data{Accounts: []*web.Account{{Name: "계정 A", Limits: []web.Limit{valid}}, {Name: "계정 B", Limits: []web.Limit{stale}}}}
		return deliverAlerts(s, f, d, c, at)
	}
	if err = call(9); err != nil || len(f.messages) > 0 {
		t.Fatal(err, f.messages)
	}
	f.fail = true
	if err = call(13); err == nil {
		t.Fatal("부분 실패 누락")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f.fail = false
	if err = call(14); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		ms := f.messages[id]
		if len(ms) != 1 {
			t.Fatal(id, ms)
		}
		for _, want := range []string{"2건", "출력 10", "0%", "확인 불가 1", "추천 Codex 계정 A"} {
			if !strings.Contains(ms[0].Body, want) {
				t.Fatal(ms[0])
			}
		}
	}
	if err = deliverAlerts(s, f, web.Data{}, c, end.AddDate(0, 0, 7).Add(12*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if body := f.messages["a"][1].Body; !strings.Contains(body, "1건") {
		t.Fatal(body)
	}
	if err = deliverAlerts(s, f, web.Data{}, c, end.AddDate(0, 0, 14).Add(12*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if body := f.messages["a"][2].Body; !strings.Contains(body, "사용 기록 없음") {
		t.Fatal(body)
	}
}
