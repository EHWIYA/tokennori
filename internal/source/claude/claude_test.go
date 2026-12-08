package claude

import (
	"fmt"
	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestCollect(t *testing.T) {
	h := t.TempDir()
	dir := filepath.Join(h, "projects", "p", "subagents")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "test.jsonl")
	line := func(id, model string) string {
		return fmt.Sprintf(`{"timestamp":"2026-01-02T03:04:05Z","message":{"id":%q,"model":%q,"usage":{"input_tokens":2,"cache_read_input_tokens":4,"cache_creation_input_tokens":3,"output_tokens":5,"output_tokens_details":{"thinking_tokens":1}}},"type":"assistant"}`, id, model)
	}
	content := line("a", "x") + "\n" + line("a", "x") + "\n" + line("a", "x") + "\n" + line("b", "x") + "\n" + line("c", "<synthetic>") + "\n" + `{"type":"assistant","message":{}}` + "\n" + `{"type":"user"}` + "\n" + line("d", "x")
	if e := os.WriteFile(path, []byte(content), 0600); e != nil {
		t.Fatal(e)
	}
	s, e := store.Open(filepath.Join(h, "out.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a := config.Account{Home: h, ID: "test"}
	r, e := Collect(s, a)
	if e != nil || r.Added != 2 || r.Skipped != 0 || r.Files != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	var input, cached, write, output, reason int
	e = s.DB.QueryRow(`SELECT input,cached_input,cache_write,output,reasoning FROM usage WHERE event_key='msg:a'`).Scan(&input, &cached, &write, &output, &reason)
	if e != nil || input != 2 || cached != 4 || write != 3 || output != 5 || reason != 1 {
		t.Fatalf("%d %d %d %d %d %v", input, cached, write, output, reason, e)
	}
	r, e = Collect(s, a)
	if e != nil || r.Added != 0 {
		t.Fatalf("%+v %v", r, e)
	}
	f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.WriteString("\n")
	f.Close()
	r, e = Collect(s, a)
	if e != nil || r.Added != 1 {
		t.Fatalf("%+v %v", r, e)
	}
}

func TestCwd(t *testing.T) {
	h := t.TempDir()
	dir := filepath.Join(h, "projects", "p")
	os.MkdirAll(dir, 0700)
	line := func(id, cwd string) string {
		return fmt.Sprintf(`{"timestamp":"2026-01-02T03:04:05Z","cwd":%q,"message":{"id":%q,"model":"x","usage":{"output_tokens":5}},"type":"assistant"}`, cwd, id)
	}
	os.WriteFile(filepath.Join(dir, "a.jsonl"), []byte(line("a", "/w/one")+"\n"+line("b", "/w/two")+"\n"), 0600)
	s, e := store.Open(filepath.Join(h, "out.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = Collect(s, config.Account{Home: h, ID: "t"}); e != nil {
		t.Fatal(e)
	}
	var a, b string
	s.DB.QueryRow(`SELECT cwd FROM usage WHERE event_key='msg:a'`).Scan(&a)
	s.DB.QueryRow(`SELECT cwd FROM usage WHERE event_key='msg:b'`).Scan(&b)
	if a != "/w/one" || b != "/w/two" {
		t.Fatalf("%q %q", a, b)
	}
}
