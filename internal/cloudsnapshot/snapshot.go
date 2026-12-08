// Package cloudsnapshot은 NAS 밖으로 보낼 집계값의 최소 형식을 정의한다.
package cloudsnapshot

import (
	"errors"
	"math"

	"github.com/EHWIYA/tokennori/internal/web"
)

const Version = 1

var periods = [...]string{"today", "7d", "30d"}

type Snapshot struct {
	Version     int       `json:"version"`
	CollectedAt int64     `json:"last_collect"`
	Accounts    []Account `json:"accounts"`
}

type Account struct {
	ID     int              `json:"id"`
	Usage  map[string]Usage `json:"usage"`
	Limits []Limit          `json:"limits"`
}

type Usage struct {
	Total web.Counts            `json:"total"`
	Tools map[string]web.Counts `json:"tools"`
}

type Limit struct {
	Source   string  `json:"source"`
	Minutes  int64   `json:"window_minutes"`
	Used     float64 `json:"used_percent"`
	Reset    int64   `json:"resets_at"`
	Observed int64   `json:"observed_at"`
}

// FromDashboard는 표시용 원본 JSON을 복사하지 않고 허용 필드만 새로 만든다.
// 계정 ID는 이 스냅샷 안의 순번이며 장기 식별자가 아니다.
func FromDashboard(d web.Data) (Snapshot, error) {
	s := Snapshot{Version: Version, Accounts: make([]Account, 0, len(d.Accounts))}
	if d.LastCollect == nil {
		return Snapshot{}, errors.New("수집 시각 없음")
	}
	s.CollectedAt = *d.LastCollect
	for i, src := range d.Accounts {
		if src == nil {
			return Snapshot{}, errors.New("빈 계정")
		}
		a := Account{ID: i + 1, Usage: make(map[string]Usage, len(periods)), Limits: make([]Limit, 0, len(src.Limits))}
		for _, p := range periods {
			in := src.Usage[p]
			if in == nil || in.SourceCounts == nil {
				return Snapshot{}, errors.New("기간 집계 없음")
			}
			out := Usage{Total: in.Total, Tools: make(map[string]web.Counts)}
			for source, counts := range in.SourceCounts {
				tool, ok := map[string]string{"codex": "Codex", "claude": "Claude Code", "hermes": "Hermes"}[source]
				if !ok {
					return Snapshot{}, errors.New("알 수 없는 수집 출처")
				}
				out.Tools[tool] = counts
			}

			a.Usage[p] = out
		}
		for _, l := range src.Limits {
			a.Limits = append(a.Limits, Limit{Source: l.Source, Minutes: l.Minutes, Used: l.Used, Reset: l.Resets, Observed: l.Observed})
		}
		s.Accounts = append(s.Accounts, a)
	}
	if !s.valid() {
		return Snapshot{}, errors.New("집계 형식이 맞지 않음")
	}
	return s, nil
}

func values(c web.Counts) [6]int64 {
	return [6]int64{c.Count, c.Input, c.CachedInput, c.CacheWrite, c.Output, c.Reasoning}
}

func (s Snapshot) valid() bool {
	if s.Version != Version || s.CollectedAt <= 0 || s.Accounts == nil || len(s.Accounts) > 100 {
		return false
	}
	for i, a := range s.Accounts {
		if a.ID != i+1 || len(a.Usage) != len(periods) || a.Limits == nil || len(a.Limits) > 100 {
			return false
		}
		for _, p := range periods {
			u, ok := a.Usage[p]
			if !ok || u.Tools == nil {
				return false
			}
			for _, n := range values(u.Total) {
				if n < 0 {
					return false
				}
			}
			for tool, c := range u.Tools {
				switch tool {
				case "Codex", "Claude Code", "Hermes":
				default:
					return false
				}
				for _, n := range values(c) {
					if n < 0 {
						return false
					}
				}
			}
		}
		for _, l := range a.Limits {
			if (l.Source != "codex" && l.Source != "claude") || l.Minutes <= 0 || l.Reset <= 0 || l.Observed <= 0 || math.IsNaN(l.Used) || math.IsInf(l.Used, 0) || l.Used < 0 {
				return false
			}
		}
	}
	return true
}
