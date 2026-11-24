package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EHWIYA/tokennori/internal/version"
)

func TestVersionFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"--version"}, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, errOut.String())
	}
	if got, want := out.String(), "tokennori "+version.Version+"\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestNoArguments(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
}

func TestUnknownFlagFails(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"--nope"}, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestCollectCommand(t *testing.T) {
	h := t.TempDir()
	if err := os.MkdirAll(filepath.Join(h, ".codex", "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := run([]string{"collect", "--home", h, "--db", filepath.Join(h, "x.db"), "--config", filepath.Join(h, "missing.json")}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), ".codex") {
		t.Fatalf("code=%d output=%q error=%q", code, out.String(), errOut.String())
	}
}

func TestCollectThreeSources(t *testing.T) {
	h := t.TempDir()
	for _, dir := range []string{".codex/sessions", ".claude/projects/p", ".hermes"} {
		if e := os.MkdirAll(filepath.Join(h, dir), 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(h, ".claude/projects/p/a.jsonl"), []byte(`{"type":"assistant","timestamp":"2026-01-02T03:04:05Z","message":{"id":"m","model":"x","usage":{"input_tokens":2}}}`+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", filepath.Join(h, ".hermes/state.db"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`CREATE TABLE session_model_usage(session_id TEXT, model TEXT, billing_provider TEXT, billing_base_url TEXT, billing_mode TEXT, task TEXT, input_tokens INTEGER, output_tokens INTEGER, cache_read_tokens INTEGER, cache_write_tokens INTEGER, reasoning_tokens INTEGER, last_seen REAL); INSERT INTO session_model_usage VALUES('s','m','','','','',1,2,3,4,5,1000)`)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	var out, errOut bytes.Buffer
	code := run([]string{"collect", "--home", h, "--config", filepath.Join(h, "missing"), "--db", filepath.Join(h, "out.db")}, &out, &errOut)
	if code != 0 || errOut.Len() != 0 {
		t.Fatalf("code=%d error=%q", code, errOut.String())
	}
	for _, name := range []string{"codex", "claude", "hermes"} {
		if !strings.Contains(out.String(), name) {
			t.Fatalf("output=%q", out.String())
		}
	}
}

func TestOfficialDisabled(t *testing.T) {
	h := t.TempDir()
	if err := os.MkdirAll(filepath.Join(h, ".codex", "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(h, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"official_limits":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	code := run([]string{"collect", "--home", h, "--config", cfg, "--db", filepath.Join(h, "out.db"), "--force-limits"}, &out, &errs)
	if code != 0 || strings.Contains(out.String(), "한도  ") {
		t.Fatal(code, out.String(), errs.String())
	}
}

func TestCollectOfficialFailureAndForce(t *testing.T) {
	h := t.TempDir()
	if err := os.MkdirAll(filepath.Join(h, ".codex", "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"collect", "--quiet", "--home", h, "--config", filepath.Join(h, "missing"), "--db", filepath.Join(h, "out.db")}
	var out, errs bytes.Buffer
	if code := run(args, &out, &errs); code != 0 || out.Len() != 0 || !strings.Contains(errs.String(), "로그인 파일 없음") {
		t.Fatal(code, out.String(), errs.String())
	}
	out.Reset()
	errs.Reset()
	if code := run(args, &out, &errs); code != 0 || errs.Len() != 0 {
		t.Fatal(code, errs.String())
	}
	out.Reset()
	errs.Reset()
	if code := run(append(args, "--force-limits"), &out, &errs); code != 0 || !strings.Contains(errs.String(), "로그인 파일 없음") {
		t.Fatal(code, errs.String())
	}
}
