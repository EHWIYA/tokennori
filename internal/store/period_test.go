package store

import (
	"path/filepath"
	"testing"
)

func TestOfficialPeriodObservations(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	l := Limit{Source: "codex", Account: "a", ID: "codex", Window: "week", Minutes: 10080, ResetsAt: 1000000, ObservedAt: 999000, Used: 51}
	put := func() {
		t.Helper()
		if err := ObservePeriod(tx, l); err != nil {
			t.Fatal(err)
		}
	}
	put()
	l.ResetsAt += 600
	l.ObservedAt = l.ResetsAt - 120
	l.Used = 80
	put()
	l.ObservedAt -= 60
	l.Used = 100
	put()
	l.ResetsAt += 604800
	l.ObservedAt = l.ResetsAt - 1000
	put()
	got, err := ClosedPeriods(tx, l, l.ResetsAt+1)
	if err != nil || len(got) != 2 {
		t.Fatalf("기간 %v, 오류 %v", got, err)
	}
	if got[0].Remaining != nil || got[1].Remaining == nil || *got[1].Remaining != 20 {
		t.Fatalf("종료 관측 %+v", got)
	}
}
