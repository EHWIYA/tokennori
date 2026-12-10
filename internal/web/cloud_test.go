package web

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/demo"
	"github.com/EHWIYA/tokennori/internal/store"
)

func TestCloudSnapshotParityAndPrivacy(t *testing.T) {
	now := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	s, err := store.Open(filepath.Join(t.TempDir(), "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = demo.Seed(s, now); err != nil {
		t.Fatal(err)
	}
	c := demo.Config()
	c.Codex[0].Name = "SYNTH_ACCOUNT_PRIVATE"
	c.Hermes[0].Name = "Codex" // Even a configured alias equal to another tool stays Hermes.
	c.Projects = map[string][]string{"SYNTH_PROJECT_PRIVATE": {"/home/demo/apps/alpha"}}
	c.PushKey = "SYNTH_PUSH_PRIVATE"
	for _, q := range []string{
		`UPDATE usage SET model='SYNTH_MODEL_PRIVATE' WHERE source='hermes'`,
		`UPDATE limits SET limit_id='SYNTH_LIMIT_PRIVATE',plan_type='SYNTH_PLAN_PRIVATE',observed_at=observed_at-60 WHERE source='claude' AND window_minutes=300`,
		`UPDATE meta SET value='{"ok":false,"message":"SYNTH_ERROR_PRIVATE"}' WHERE key LIKE 'official_status:%codex-b'`,
		`INSERT INTO files(path,state) VALUES('/SYNTH_FILE_PRIVATE','SYNTH_LOG_PRIVATE')`,
	} {
		if _, err = s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	local, err := Build(s.DB, c, now)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("a", 32)
	body, err := BuildCloud(s.DB, c, now, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"SYNTH_", "/home/demo", "계정 B", "model-large", "push_key", key} {
		if bytes.Contains(body, []byte(forbidden)) {
			t.Errorf("forbidden marker: %q", forbidden)
		}
	}
	again, err := BuildCloud(s.DB, c, now, key)
	if err != nil || !bytes.Equal(body, again) {
		t.Fatal("snapshot not deterministic")
	}
	d, err := DecodeCloud(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Accounts) != len(local.Accounts) || len(d.Periods) != 3 || d.LastCollect == nil || *d.LastCollect != now.Unix() {
		t.Fatal("dashboard shape changed")
	}
	hermes, history, closed, older, projects, estimate := false, false, false, false, false, false
	for _, p := range d.Periods {
		var source, cloud Counts
		for _, a := range local.Accounts {
			add(&source, a.Usage[p.ID].Total)
		}
		for _, a := range d.Accounts {
			u := a.Usage[p.ID]
			add(&cloud, u.Total)
			for _, b := range u.Buckets {
				hermes = hermes || b.Tools["Hermes"] > 0
			}
			projects = projects || len(u.Projects) > 0
			estimate = estimate || u.Estimate.Known > 0
			for _, l := range a.Limits {
				history = history || len(l.History) > 0
				closed = closed || len(l.Closed) > 0
				older = older || l.Observed == now.Unix()-60
			}
		}
		if source != cloud {
			t.Errorf("%s totals changed", p.ID)
		}
	}
	if !hermes || !history || !closed || !older || !projects || !estimate || len(d.Failures) == 0 || len(d.Advice) == 0 {
		t.Fatal("missing tools, charts, observations, or quota context")
	}
	if local.PushKey != c.PushKey {
		t.Fatal("NAS push changed")
	}
	if _, err := DecodeCloud(bytes.Replace(body, []byte(`"model":"`), []byte(`"model":"synthetic raw `), 1)); err == nil {
		t.Fatal("accepted raw model")
	}
	if _, err := DecodeCloud(append([]byte(`{"push_key":"fake",`), body[1:]...)); err == nil {
		t.Fatal("accepted unknown field")
	}
}

func TestCloudSnapshotRealNames(t *testing.T) {
	now := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	s, err := store.Open(filepath.Join(t.TempDir(), "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = demo.Seed(s, now); err != nil {
		t.Fatal(err)
	}
	c := demo.Config()
	c.CloudRealNames = true
	c.PushKey = "SYNTH_PUSH_PRIVATE"
	body, err := BuildCloud(s.DB, c, now, strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body, []byte(`"계정 B"`)) || !bytes.Contains(body, []byte("model-large")) || !bytes.Contains(body, []byte(`"named":true`)) {
		t.Fatal("real names missing")
	}
	for _, forbidden := range []string{"SYNTH_", "/home/demo", "push_key"} {
		if bytes.Contains(body, []byte(forbidden)) {
			t.Errorf("forbidden marker: %q", forbidden)
		}
	}
	if _, err := DecodeCloud(body); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeCloud(bytes.Replace(body, []byte(`"계정 B"`), []byte(`"계정 <b>"`), 1)); err == nil {
		t.Fatal("accepted markup in a real name")
	}
	if _, err := DecodeCloud(bytes.Replace(body, []byte(`"named":true`), []byte(`"named":false`), 1)); err == nil {
		t.Fatal("accepted real names without the named flag")
	}
}
