package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscovery(t *testing.T) {
	h := t.TempDir()
	for _, n := range []string{".codex", ".codex-x"} {
		if e := os.MkdirAll(filepath.Join(h, n, "sessions"), 0700); e != nil {
			t.Fatal(e)
		}
	}
	os.Mkdir(filepath.Join(h, ".codex-y"), 0700)
	p := filepath.Join(h, "config.json")
	os.WriteFile(p, []byte(`{"codex":[{"home":"~/.codex","name":"계정 A"}],"claude":[]}`), 0600)
	c, e := Load(p, h)
	if e != nil || len(c.Codex) != 2 || c.Codex[0].Name != "계정 A" || c.Codex[1].ID != ".codex-x" {
		t.Fatalf("%+v %v", c, e)
	}
}

func TestMoreDiscovery(t *testing.T) {
	h := t.TempDir()
	for _, p := range []string{".claude/projects", ".claude-x/projects", ".claude-y", ".hermes/profiles/p1"} {
		if e := os.MkdirAll(filepath.Join(h, p), 0700); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range []string{".hermes/state.db", ".hermes/profiles/p1/state.db"} {
		if e := os.WriteFile(filepath.Join(h, p), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	p := filepath.Join(h, "config.json")
	os.WriteFile(p, []byte(`{"claude":[{"home":"~/.claude","name":"계정 A"}],"hermes":[{"home":"~/.hermes","name":"계정 B"}]}`), 0600)
	c, e := Load(p, h)
	if e != nil || len(c.Claude) != 2 || c.Claude[0].Name != "계정 A" || c.Claude[1].ID != ".claude-x" || len(c.Hermes) != 2 || c.Hermes[0].ID != "default" || c.Hermes[0].Name != "계정 B" || c.Hermes[1].ID != "p1" {
		t.Fatalf("%+v %v", c, e)
	}
}
