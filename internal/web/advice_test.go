package web

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

func f(v float64) *float64 { return &v }

func TestPlan(t *testing.T) {
	now := int64(1_800_000_000)
	day := int64(86400)
	for _, tc := range []struct {
		name     string
		l        Limit
		leftover *float64
		budget   *float64
		expiring bool
	}{
		{"주간 3일 남음, 40% 사용, 예상 60%", Limit{Minutes: 10080, Used: 40, Projected: f(60), Resets: now + 3*day, Observed: now, Pace: "ok"}, f(40), f(20), false},
		{"주간 20시간 남음, 예상 50% → 곧 사라짐", Limit{Minutes: 10080, Used: 45, Projected: f(50), Resets: now + 20*3600, Observed: now, Pace: "ok"}, f(50), f(55), true},
		{"주간 20시간 남음이어도 25%만 남으면 아님", Limit{Minutes: 10080, Used: 70, Projected: f(75), Resets: now + 20*3600, Observed: now, Pace: "fast"}, f(25), f(30), false},
		{"예측이 없으면 지금 % 기준", Limit{Minutes: 10080, Used: 10, Resets: now + 6*day + 23*3600, Observed: now, Pace: "ok"}, f(90), f(12.9), false},
		{"100% 넘을 예상이면 남는 것 0", Limit{Minutes: 10080, Used: 60, Projected: f(130), Resets: now + 2*day, Observed: now, Pace: "danger"}, f(0), f(20), false},
		{"30분 넘은 값으로는 곧 사라짐 안 함", Limit{Minutes: 10080, Used: 20, Projected: f(30), Resets: now + 3600, Observed: now - 1900, Pace: "ok"}, f(70), f(80), false},
		{"5시간은 남는 %만, 권장량·곧 사라짐 없음", Limit{Minutes: 300, Used: 30, Projected: f(40), Resets: now + 3600, Observed: now, Pace: "ok"}, f(60), nil, false},
		{"초기화 지남은 비움", Limit{Minutes: 10080, Used: 30, Resets: now - 1, Observed: now - 100, Pace: "reset"}, nil, nil, false},
	} {
		l := tc.l
		plan(&l, now)
		if !same(l.Leftover, tc.leftover) || !same(l.DailyBudget, tc.budget) || l.Expiring != tc.expiring {
			t.Errorf("%s: 남음 %v 권장 %v 곧 사라짐 %v", tc.name, show(l.Leftover), show(l.DailyBudget), l.Expiring)
		}
	}
}

func same(a, b *float64) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
func show(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestAdvise(t *testing.T) {
	now := int64(1_800_000_000)
	h := int64(3600)
	lim := func(src, id string, mins int64, used float64, resets int64) Limit {
		return Limit{Source: src, LimitID: id, Minutes: mins, Used: used, Resets: resets, Observed: now, Pace: "ok"}
	}
	acc := func(name string, ls ...Limit) *Account { return &Account{Name: name, Limits: ls} }
	accounts := []*Account{
		// Codex: B는 주간이 먼저 끝나지만 5시간이 92% → 막힘. C가 A보다 주간 초기화가 빠름 → C
		acc("계정 A", lim("codex", "codex", 300, 10, now+h), lim("codex", "codex", 10080, 20, now+100*h)),
		acc("계정 B", lim("codex", "codex", 300, 92, now+2*h), lim("codex", "codex", 10080, 30, now+5*h)),
		acc("계정 C", lim("codex", "codex", 10080, 50, now+30*h)),
		// Claude: D는 주간이 97%(5% 미만 남음), E는 5시간 95% → 모두 막힘 → 가장 빨리 풀리는 때
		acc("계정 D", lim("claude", "claude", 300, 10, now+h), lim("claude", "claude", 10080, 97, now+50*h)),
		acc("계정 E", lim("claude", "claude", 300, 95, now+3*h), lim("claude", "claude", 10080, 40, now+90*h)),
		// 한도가 없는 계정은 추천하지 않는다
		acc("Hermes"),
	}
	got := advise(accounts, now)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	cl, cx := got[0], got[1]
	if cl.Tool != "Claude Code" || cl.State != "wait" || cl.Account != "" || cl.Resets != now+3*h {
		t.Fatalf("Claude: %+v", cl)
	}
	if cx.Tool != "Codex" || cx.State != "go" || cx.Account != "계정 C" || cx.Resets != now+30*h || *cx.Left != 50 || cx.Kind != "주간" {
		t.Fatalf("Codex: %+v", cx)
	}
	// 주간 한도가 없으면 5시간이 덜 찬 계정
	got = advise([]*Account{acc("계정 A", lim("codex", "codex", 300, 60, now+h)), acc("계정 B", lim("codex", "codex", 300, 20, now+4*h))}, now)
	if len(got) != 1 || got[0].Account != "계정 B" {
		t.Fatalf("5시간만: %+v", got)
	}
	// 초기화가 지난 한도는 보지 않는다
	reset := lim("codex", "codex", 10080, 99, now-1)
	reset.Pace = "reset"
	if got = advise([]*Account{acc("계정 A", reset)}, now); len(got) != 0 {
		t.Fatalf("초기화 지난 한도만 있으면 추천 없음: %+v", got)
	}
}

// 오늘 쓴 %: 자정에 가장 가까운 앞 기록과 지금의 차이. 기간이 오늘 시작했으면 지금 % 그대로.
func TestTodayUsed(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 11, 24, 15, 0, 0, 0, time.UTC)
	midnight := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC).Unix()
	tx, _ := s.DB.Begin()
	put := func(acc, id string, minutes, resets, observed int64, used float64) {
		if _, err := store.PutLimit(tx, store.Limit{Source: "codex", Account: acc, ID: id, Window: "w", Minutes: minutes, Used: used, ResetsAt: resets, ObservedAt: observed}); err != nil {
			t.Fatal(err)
		}
	}
	reset := now.Unix() + 3*86400
	put("a", "codex", 10080, reset, midnight-3600, 30) // 자정 전 마지막 값
	put("a", "codex", 10080, reset, midnight+600, 31)
	put("a", "codex", 10080, reset, now.Unix(), 42)
	// 오늘 새로 시작한 기간: 자정 앞 기록이 없어도 0에서 시작
	put("b", "codex", 10080, now.Unix()+7*86400-3600, now.Unix()-1800, 4)
	put("b", "codex", 10080, now.Unix()+7*86400-3600, now.Unix(), 6)
	// 기록이 오늘부터만 있고 기간은 어제 시작: 모름
	put("c", "codex", 10080, now.Unix()+5*86400, now.Unix(), 25)
	// 자정 앞 마지막 기록이 며칠 전(수집이 비었음): 모름
	put("d", "codex", 10080, now.Unix()+20*3600, midnight-5*86400, 2)
	put("d", "codex", 10080, now.Unix()+20*3600, now.Unix(), 50)
	tx.Commit()
	d, err := Build(s.DB, config.Config{Timezone: "UTC"}, now)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]*float64{"a": f(12), "b": f(6), "c": nil, "d": nil}
	for _, a := range d.Accounts {
		l := a.Limits[0]
		if !same(l.TodayUsed, want[a.Name]) {
			t.Errorf("%s: 오늘 %v", a.Name, show(l.TodayUsed))
		}
	}
	if len(d.Advice) != 1 || d.Advice[0].Account != "d" {
		t.Fatalf("Build가 추천을 채움: %+v", d.Advice)
	}
}
