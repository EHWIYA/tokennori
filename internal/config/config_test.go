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
