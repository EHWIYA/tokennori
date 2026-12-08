package web

import (
	"math"
	"sort"
)

const (
	// expireSeconds 안에 초기화되는 하루 이상 한도는 남는 양을 '곧 사라짐'으로 알린다.
	expireSeconds = 24 * 3600
	// 이 속도면 이만큼 이상 남을 때 '곧 사라짐'이다.
	expireLeftover = 30.0
	// 이 % 이상 쓴 한도가 있으면 그 계정은 지금 쓰기 어렵다고 본다.
	blockedUsed = 90.0
	// 주간 한도가 이보다 적게 남으면 추천하지 않는다.
	minLeft = 5.0
	// 받은 지 이보다 오래된 값으로는 '곧 사라짐'을 정하지 않는다.
	staleSeconds = 1800
	// '오늘 쓴 %'의 기준 기록은 자정 앞 이 시간 안이어야 한다.
	todayBaseGap = 3 * 3600
)

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// plan은 남을 %, 하루 권장량, 곧 사라짐을 채운다. pace를 먼저 계산해야 한다.
func plan(l *Limit, now int64) {
	if l.Pace == "reset" || l.Resets <= now {
		return
	}
	end := l.Used
	if l.Projected != nil {
		end = *l.Projected
	}
	left := round1(math.Max(0, 100-math.Min(100, end)))
	l.Leftover = &left
	if l.Minutes < 1440 {
		return
	}
	remain := math.Max(0, 100-l.Used)
	secs := l.Resets - now
	days := float64(secs) / 86400
	budget := remain
	if days > 1 {
		budget = remain / days
	}
	budget = round1(budget)
	l.DailyBudget = &budget
	l.Expiring = secs <= expireSeconds && left >= expireLeftover && now-l.Observed <= staleSeconds
}

// Advice는 도구마다 지금 쓰기 좋은 계정이다.
// State가 go면 Account·Left·Resets는 그 계정의 대표 한도, wait면 Resets는 가장 빨리 풀리는 시각이다.
type Advice struct {
	Source  string   `json:"source"`
	Tool    string   `json:"tool"`
	State   string   `json:"state"`
	Account string   `json:"account"`
	Kind    string   `json:"kind"`
	Left    *float64 `json:"left_percent"`
	Resets  int64    `json:"resets_at"`
}

var adviseTools = []struct{ source, tool string }{{"claude", "Claude Code"}, {"codex", "Codex"}}

// FreshAdvice는 주간 알림 시점에도 유효한 관측으로 같은 추천 규칙을 적용한다.
func (d Data) FreshAdvice(now int64) []Advice {
	accounts := make([]*Account, 0, len(d.Accounts))
	for _, a := range d.Accounts {
		fresh := &Account{Name: a.Name}
		for _, l := range a.Limits {
			if l.Observed <= now && now-l.Observed <= staleSeconds {
				fresh.Limits = append(fresh.Limits, l)
			}
		}
		accounts = append(accounts, fresh)
	}
	return advise(accounts, now)
}

// advise는 도구마다 막히지 않은 계정 중 대표 한도(가장 긴 기간)가 가장 빨리 초기화되는 계정을 고른다.
// 먼저 끝나는 한도부터 쓰면 버리는 양이 줄어든다.
func advise(accounts []*Account, now int64) []Advice {
	out := []Advice{}
	for _, t := range adviseTools {
		type cand struct {
			a    *Account
			main Limit
		}
		var cands []cand
		var freeAt int64
		seen := false
		for _, a := range accounts {
			var main *Limit
			blocked := false
			var until int64
			for i := range a.Limits {
				l := &a.Limits[i]
				if l.unconfirmed || l.Source != t.source || l.Pace == "reset" || l.Resets <= now {
					continue
				}
				if main == nil || l.Minutes > main.Minutes || l.Minutes == main.Minutes && l.LimitID == t.source && main.LimitID != t.source {
					main = l
				}
				if l.Used >= blockedUsed {
					blocked = true
					until = max(until, l.Resets)
				}
			}
			if main == nil {
				continue
			}
			seen = true
			if main.Minutes >= 1440 && 100-main.Used < minLeft {
				blocked = true
				until = max(until, main.Resets)
			}
			if blocked {
				if freeAt == 0 || until < freeAt {
					freeAt = until
				}
				continue
			}
			cands = append(cands, cand{a, *main})
		}
		if !seen {
			continue
		}
		if len(cands) == 0 {
			out = append(out, Advice{Source: t.source, Tool: t.tool, State: "wait", Resets: freeAt})
			continue
		}
		long := func(l Limit) bool { return l.Minutes >= 1440 }
		sort.SliceStable(cands, func(i, j int) bool {
			x, y := cands[i].main, cands[j].main
			if long(x) != long(y) {
				return long(x)
			}
			if long(x) && x.Resets != y.Resets {
				return x.Resets < y.Resets
			}
			if x.Used != y.Used {
				return x.Used < y.Used
			}
			return cands[i].a.Name < cands[j].a.Name
		})
		best := cands[0]
		left := round1(math.Max(0, 100-best.main.Used))
		out = append(out, Advice{Source: t.source, Tool: t.tool, State: "go", Account: best.a.Name, Kind: kind(best.main.Minutes), Left: &left, Resets: best.main.Resets})
	}
	return out
}
