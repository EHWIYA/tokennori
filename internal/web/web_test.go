package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

func TestBuildAndWrite(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	c := config.Config{Timezone: "Asia/Seoul", Codex: []config.Account{{ID: "c", Name: "계정 A"}}, Hermes: []config.Account{{ID: "h", Name: "Hermes", Providers: map[string]string{"openai": "계정 A"}}}}
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.Usage{{Source: "codex", Account: "c", Key: "1", Model: "model-a", TS: now.Unix(), Output: 10, Input: 3}, {Source: "hermes", Account: "h:openai", Key: "2", Model: "model-b", TS: now.Add(-24 * time.Hour).Unix(), Output: 20}, {Source: "hermes", Account: "h:anthropic", Key: "3", Model: "model-c", TS: now.AddDate(0, 0, -7).Unix(), Output: 30}, {Source: "claude", Account: "other", Key: "4", Model: "model-d", TS: now.AddDate(0, 0, -30).Unix(), Output: 100}} {
		if _, err = store.PutUsage(tx, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.PutLimit(tx, store.Limit{Source: "codex", Account: "c", ID: "codex", Window: "week", Minutes: 10080, Used: 11, ResetsAt: now.Unix() + 100, ObservedAt: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	d, err := Build(s.DB, c, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Accounts) != 3 || d.Accounts[0].Name != "계정 A" || d.Accounts[1].Name != "Hermes · anthropic" {
		t.Fatalf("계정 순서: %+v", d.Accounts)
	}
	a := d.Accounts[0]
	if a.Usage["today"].Total.Output != 10 || a.Usage["7d"].Total.Output != 30 || a.Usage["7d"].Rows[0].Tool != "Hermes" || d.Accounts[1].Usage["7d"].Total.Output != 0 || d.Accounts[1].Usage["30d"].Total.Output != 30 {
		t.Fatalf("기간 합계: %+v", d.Accounts)
	}
	target := filepath.Join(dir, "web")
	if err = Write(s.DB, c, target, now); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(target, "index.html")
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err = os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	if err = Write(s.DB, c, target, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(p)
	if err != nil || !info.ModTime().Equal(old) {
		t.Fatal("동일한 화면을 다시 씀", err)
	}
	for _, name := range []string{"index.html", "data.json"} {
		info, err = os.Stat(filepath.Join(target, name))
		if err != nil || info.Mode().Perm() != 0644 {
			t.Fatal(name, info, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(target, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded Data
	if err = json.Unmarshal(b, &decoded); err != nil || decoded.GeneratedAt != now.Add(time.Minute).Unix() {
		t.Fatal(err)
	}
}
func TestDemo(t *testing.T) {
	b, err := os.ReadFile("../../testdata/web/data.json")
	if err != nil {
		t.Fatal(err)
	}
	var d Data
	if err = json.Unmarshal(b, &d); err != nil || len(d.Accounts) < 2 || len(d.Periods) != 3 {
		t.Fatal("데모 형식", err)
	}
}

func TestOfficialStatus(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []store.Limit{{Source: "claude", Account: "a", ID: "claude", Window: "five_hour", Minutes: 300}, {Source: "claude", Account: "a", ID: "sonnet", Window: "seven_day", Minutes: 10080}} {
		if _, err = store.PutLimit(tx, l); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = s.SetMeta("official_status:claude:a", `{"at":1,"ok":false,"message":"로그인 만료"}`); err != nil {
		t.Fatal(err)
	}
	d, err := Build(s.DB, config.Config{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a := d.Accounts[0]
	if a.LimitsStatus != "로그인 만료" || a.LimitsNote != "" || len(a.Limits) != 2 || a.Limits[0].Kind != "5시간" || a.Limits[1].Kind != "주간" {
		t.Fatalf("%+v", a)
	}
	b, err := json.Marshal(a)
	if err != nil || !strings.Contains(string(b), `"limits_status":"로그인 만료"`) {
		t.Fatal(string(b), err)
	}
}
