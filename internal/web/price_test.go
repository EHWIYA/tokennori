package web

import (
	"testing"

	"github.com/EHWIYA/tokennori/internal/config"
)

func TestEstimatePartial(t *testing.T) {
	price, free, output := 2.0, 0.0, 1000.0
	u := Usage{Rows: []Row{{"Codex", "sample", Counts{Input: 1000000, CachedInput: 300, CacheWrite: 100, Output: 500, Reasoning: 200}}}}
	e := estimate(u.Rows, map[string]config.Price{"sample": {Input: &price, CachedInput: &free, Output: &output}})
	if e.USD != 2.5 || e.Known != 3 || e.Unknown != 1 {
		t.Fatal(e)
	}
}
