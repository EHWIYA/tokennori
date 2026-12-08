// 패키지 demo는 실제 기록 없이 볼 수 있는 가짜 데이터를 만든다.
package demo

import (
	"database/sql"
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

// Config는 가짜 계정과 도구 이름을 돌려준다.
func Config() config.Config {
	input, cached, output := 2.0, 0.0, 8.0
	return config.Config{Prices: map[string]config.Price{"model-large": {Input: &input, CachedInput: &cached, Output: &output}}, Timezone: "Asia/Seoul", Home: "/home/demo", Codex: []config.Account{{ID: ".codex-a", Name: "계정 A"}, {ID: ".codex-b", Name: "계정 B"}}, Claude: []config.Account{{ID: ".claude-c", Name: "계정 C"}}, Hermes: []config.Account{{ID: "demo", Name: "Hermes", Providers: map[string]string{"anthropic": "계정 C", "openai-codex": "계정 B"}}}}
}

// Seed는 일정한 난수로 최근 30일의 가짜 사용량과 한도를 저장한다.
func Seed(s *store.Store, now time.Time) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rng := rand.New(rand.NewSource(28))
	accounts := []struct {
		source, id string
		models     []string
	}{
		{"codex", ".codex-a", []string{"model-large", "model-medium", "model-small"}},
		{"codex", ".codex-b", []string{"model-large", "model-medium", "model-small"}},
		{"claude", ".claude-c", []string{"assistant-pro", "assistant-fast"}},
		{"hermes", "demo:anthropic", []string{"assistant-pro", "assistant-fast"}},
		{"hermes", "demo:openai-codex", []string{"model-large", "model-medium"}},
	}
	// 가짜 작업 폴더: 많이 쓰는 순서대로 무게를 둔다. 홈 폴더는 "일반"으로 보인다.
	dirs := []struct {
		path   string
		weight int
	}{{"/home/demo/apps/alpha", 6}, {"/home/demo/apps/beta", 4}, {"/home/demo/apps/gamma", 2}, {"/home/demo/notes", 1}, {"/home/demo", 2}}
	pick := func() string {
		total := 0
		for _, d := range dirs {
			total += d.weight
		}
		n := rng.Intn(total)
		for _, d := range dirs {
			if n < d.weight {
				return d.path
			}
			n -= d.weight
		}
		return ""
	}
	for day := 0; day < 30; day++ {
		for _, a := range accounts {
			count := 5 + rng.Intn(16)
			if a.source == "hermes" {
				count = rng.Intn(3)
			}
			for i := 0; i < count; i++ {
				input := int64(300 + rng.Intn(3000))
				output := int64(300 + rng.Intn(3000))
				u := store.Usage{Source: a.source, Account: a.id, Key: fmt.Sprintf("%d-%d", day, i), Model: a.models[rng.Intn(len(a.models))], Cwd: pick(), TS: now.Add(-time.Duration(day)*24*time.Hour - time.Duration(rng.Intn(360))*time.Minute).Unix(), Input: input, CachedInput: input * int64(20+rng.Intn(40)), Output: output, Reasoning: output / 3}
				if _, err = store.PutUsage(tx, u); err != nil {
					return err
				}
			}
		}
	}
	for _, l := range []store.Limit{
		{Source: "codex", Account: ".codex-a", ID: "codex", Window: "week", Minutes: 10080, Used: 23, ResetsAt: now.Add(53 * time.Hour).Unix()},
		{Source: "codex", Account: ".codex-b", ID: "codex", Window: "week", Minutes: 10080, Used: 71, ResetsAt: now.Add(19 * time.Hour).Unix()},
		{Source: "claude", Account: ".claude-c", ID: "claude", Window: "five_hour", Minutes: 300, Used: 92, ResetsAt: now.Add(100 * time.Minute).Unix()},
		{Source: "claude", Account: ".claude-c", ID: "claude", Window: "week", Minutes: 10080, Used: 48, ResetsAt: now.Add(96 * time.Hour).Unix()},
	} {
		l.Plan = "demo"
		for week := 1; week <= 4 && l.Minutes == 10080; week++ {
			h := l
			h.ResetsAt -= int64(week) * 7 * 86400
			h.ObservedAt = h.ResetsAt - 120
			h.Used = float64(51 + week*7)
			if week == 3 {
				h.ObservedAt -= 900
			}
			if err = store.ObservePeriod(tx, h); err != nil {
				return err
			}
		}
		if err = seedHistory(tx, rng, l, now.Unix()); err != nil {
			return err
		}
		l.ObservedAt = now.Unix()
		if _, err = store.PutLimit(tx, l); err != nil {
			return err
		}
	}
	for _, key := range []string{"official_status:codex:.codex-a", "official_status:claude:.claude-c"} {
		if _, err = tx.Exec(`INSERT OR REPLACE INTO meta VALUES(?,?)`, key, fmt.Sprintf(`{"ok":true,"at":%d}`, now.Unix())); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`INSERT OR REPLACE INTO meta VALUES('official_status:codex:.codex-b',?)`, fmt.Sprintf(`{"ok":false,"at":%d,"since":%d,"message":"조회 제한(잠시 뒤 다시)"}`, now.Unix(), now.Unix())); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO meta(key,value) VALUES('last_collect',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, strconv.FormatInt(now.Unix(), 10)); err != nil {
		return err
	}
	return tx.Commit()
}

// seedHistory는 한도마다 지난 기간 전체와 이번 기간 지금까지의 가짜 5분 기록을 만든다.
// 사용률은 들쭉날쭉하게 늘고 이번 기간은 지금 값(l.Used)에서 끝난다.
func seedHistory(tx *sql.Tx, rng *rand.Rand, l store.Limit, now int64) error {
	w := l.Minutes * 60
	step := int64(store.HistorySlot)
	if w > 86400 {
		step = 3600 // 주간은 한 시간 간격으로 충분하다
	}
	start := l.ResetsAt - w
	// 지난 기간 마지막 값: 이번 기간 속도를 기준으로 조금 덜 또는 더 쓴 정도
	frac := math.Max(0.1, float64(now-start)/float64(w))
	prevFinal := math.Min(100, math.Round(l.Used/frac*(0.55+rng.Float64()*0.5)))
	for _, part := range []struct {
		from, to, resets int64
		final            float64
	}{{start - w, start, start, prevFinal}, {start, now, l.ResetsAt, l.Used}} {
		var curve []float64
		total := 0.0
		for t := part.from; t < part.to; t += step {
			x := rng.Float64() * rng.Float64() * 2 // 쉬는 시간이 많고 가끔 몰아 쓴다
			total += x
			curve = append(curve, total)
		}
		for k, c := range curve {
			h := l
			h.ResetsAt = part.resets
			h.ObservedAt = part.from + int64(k)*step
			h.Used = math.Round(c/total*part.final*10) / 10
			if _, err := store.PutLimit(tx, h); err != nil {
				return err
			}
		}
	}
	return nil
}
