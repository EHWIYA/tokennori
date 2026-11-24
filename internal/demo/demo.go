// 패키지 demo는 실제 기록 없이 볼 수 있는 가짜 데이터를 만든다.
package demo

import (
	"fmt"
	"math/rand"
	"strconv"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

// Config는 가짜 계정과 도구 이름을 돌려준다.
func Config() config.Config {
	return config.Config{Timezone: "Asia/Seoul", Codex: []config.Account{{ID: ".codex-a", Name: "계정 A"}, {ID: ".codex-b", Name: "계정 B"}}, Claude: []config.Account{{ID: ".claude-c", Name: "계정 C"}}, Hermes: []config.Account{{ID: "demo", Name: "Hermes", Providers: map[string]string{"anthropic": "계정 C", "openai-codex": "계정 B"}}}}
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
	for day := 0; day < 30; day++ {
		for _, a := range accounts {
			count := 5 + rng.Intn(16)
			if a.source == "hermes" {
				count = rng.Intn(3)
			}
			for i := 0; i < count; i++ {
				input := int64(300 + rng.Intn(3000))
				output := int64(300 + rng.Intn(3000))
				u := store.Usage{Source: a.source, Account: a.id, Key: fmt.Sprintf("%d-%d", day, i), Model: a.models[rng.Intn(len(a.models))], TS: now.Add(-time.Duration(day)*24*time.Hour - time.Duration(rng.Intn(360))*time.Minute).Unix(), Input: input, CachedInput: input * int64(20+rng.Intn(40)), Output: output, Reasoning: output / 3}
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
		l.ObservedAt = now.Unix()
		if _, err = store.PutLimit(tx, l); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`INSERT INTO meta(key,value) VALUES('last_collect',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, strconv.FormatInt(now.Unix(), 10)); err != nil {
		return err
	}
	return tx.Commit()
}
