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

func TestMovedHomeKeepsStoreID(t *testing.T) {
	h := t.TempDir()
	if e := os.MkdirAll(filepath.Join(h, "profiles", "codex", "b", "sessions"), 0700); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(h, "config.json")
	os.WriteFile(p, []byte(`{"codex":[{"home":"~/profiles/codex/b","name":"계정 B","id":".codex-b"}],"skip_auto_discovery":true}`), 0600)
	c, e := Load(p, h)
	if e != nil || len(c.Codex) != 1 || c.Codex[0].ID != ".codex-b" || c.Codex[0].Home != filepath.Join(h, "profiles", "codex", "b") {
		t.Fatalf("%+v %v", c.Codex, e)
	}
}

func TestHiddenAccount(t *testing.T) {
	h := t.TempDir()
	for _, n := range []string{".codex/sessions", ".claude-x/projects", ".hermes/profiles/p1"} {
		if e := os.MkdirAll(filepath.Join(h, n), 0700); e != nil {
			t.Fatal(e)
		}
	}
	os.WriteFile(filepath.Join(h, ".hermes/profiles/p1/state.db"), nil, 0600)
	p := filepath.Join(h, "config.json")
	os.WriteFile(p, []byte(`{"claude":[{"home":"~/.claude-x","hidden":true}],"hermes":[{"home":"~/.hermes/profiles/p1","hidden":true}]}`), 0600)
	c, e := Load(p, h)
	if e != nil || len(c.Claude) != 0 || len(c.Hermes) != 0 || len(c.Codex) != 1 {
		t.Fatalf("hidden accounts must not be collected or rediscovered: %+v %v", c, e)
	}
	if !c.Hidden("claude", ".claude-x") || !c.Hidden("hermes", "p1:anthropic") || c.Hidden("codex", ".codex") {
		t.Fatal("hidden lookup")
	}
	where, args := c.HiddenFilter()
	if where != " AND NOT ((source=? AND (account=? OR account LIKE ?)) OR (source=? AND account=?))" || len(args) != 5 {
		t.Fatalf("filter: %q %v", where, args)
	}
}

func TestLabelTool(t *testing.T) {
	c := Config{Codex: []Account{{ID: "c", Name: "계정 A"}}}
	for _, tc := range []struct{ source, id, name, tool string }{
		{"codex", "c", "계정 A", "Codex"},
		{"claude", "x", "x", "Claude Code"},
		{"hermes", "h:openai", "h · openai", "h"},
	} {
		if name, tool := c.Label(tc.source, tc.id); name != tc.name || tool != tc.tool {
			t.Errorf("%s/%s: %q %q", tc.source, tc.id, name, tool)
		}
	}
}

func TestProject(t *testing.T) {
	h := "/home/demo"
	c := Config{Home: h, Projects: map[string][]string{"묶음": {"~/side", "~/apps/beta"}, "알파 하위": {"~/apps/alpha/sub"}}}
	for _, tc := range []struct{ cwd, want string }{
		{"", "알 수 없음"},
		{"/home/demo", "일반"},
		{"/home/demo/.hermes/cache/x", "일반"},
		{"/home/demo/apps/alpha", "alpha"},
		{"/home/demo/apps/alpha/web/src", "alpha"},
		{"/home/demo/apps/alpha/sub/x", "알파 하위"}, // 더 긴 설정 경로가 먼저
		{"/home/demo/apps", "apps"},
		{"/home/demo/apps/beta", "묶음"},
		{"/home/demo/side/tool", "묶음"},
		{"/home/demo/sidecar", "sidecar"}, // 이름만 겹치는 폴더는 묶지 않음
		{"/home/demo/backup/job", "backup"},
		{"/tmp/x", "기타"},
	} {
		if got := c.Project(tc.cwd); got != tc.want {
			t.Errorf("%q → %q, 기대 %q", tc.cwd, got, tc.want)
		}
	}
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"projects":{"묶음":["~/side"]},"skip_auto_discovery":true}`), 0600)
	loaded, e := Load(p, h)
	if e != nil || loaded.Home != h || loaded.Project("/home/demo/side") != "묶음" {
		t.Fatalf("%+v %v", loaded, e)
	}
}

func TestNegativePrice(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	if err := os.WriteFile(path, []byte(`{"prices":{"sample":{"input":-1}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, home); err == nil {
		t.Fatal("음수 단가 허용")
	}
}
