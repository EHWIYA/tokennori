package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

func TestCollect(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".codex")
	dir := filepath.Join(home, "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(filepath.Join(root, "db", "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := config.Account{Home: home, ID: ".codex"}
	path := filepath.Join(dir, "a.jsonl")
	line := func(typ, payload string) string {
		return fmt.Sprintf(`{"timestamp":"2026-01-02T03:04:05Z","type":"%s","payload":%s}`+"\n", typ, payload)
	}
	usage := func(id string) string {
		return line("token_usage_record", fmt.Sprintf(`{"response_id":"%s","usage":{"input_tokens":10,"cached_input_tokens":3}}`, id))
	}
	content := line("turn_context", `{"model":"model-a"}`) + usage("a") + usage("b") + `{"type":"token_usage_record","payload":{` + "\n" + line("unknown", `{}`) + `{"type":"other","text":"` + strings.Repeat("x", 5*1024*1024) + `"}` + "\n"
	if err = os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Collect(s, a)
	// 대상 종류인데 깨진 줄 1개만 건너뛴 줄로 센다(무관한 줄·긴 줄은 세지 않음).
	if err != nil || r.Added != 2 || r.Skipped != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	var count, input, cached int64
	var model string
	if err = s.DB.QueryRow(`SELECT count(*),min(model),sum(input),sum(cached_input) FROM usage`).Scan(&count, &model, &input, &cached); err != nil || count != 2 || model != "model-a" {
		t.Fatalf("%d %s %v", count, model, err)
	}
	// input_tokens 10 중 캐시 3 → 저장 기준은 캐시 제외 7
	if input != 14 || cached != 6 {
		t.Fatalf("input %d cached %d", input, cached)
	}
	r, err = Collect(s, a)
	if err != nil || r.Read != 0 || r.Added != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	partial := strings.TrimSuffix(usage("c"), "\n")
	fmt.Fprint(f, partial)
	f.Close()
	r, err = Collect(s, a)
	if err != nil || r.Added != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	f, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, "\n")
	f.Close()
	r, err = Collect(s, a)
	if err != nil || r.Added != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}
func TestLegacyAndLimits(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".codex")
	dir := filepath.Join(home, "sessions")
	os.MkdirAll(dir, 0700)
	s, e := store.Open(filepath.Join(root, "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a := config.Account{Home: home, ID: ".codex"}
	makeLine := func(date string, used int) string {
		return fmt.Sprintf(`{"timestamp":"%s","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":20},"last_token_usage":{"input_tokens":10}},"rate_limits":{"primary":{"used_percent":%d,"window_minutes":60}}}}`+"\n", date, used)
	}
	newer := makeLine("2026-02-01T00:00:00Z", 20)
	os.WriteFile(filepath.Join(dir, "a.jsonl"), []byte(newer+newer), 0600)
	r, e := Collect(s, a)
	if e != nil || r.Added != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	os.WriteFile(filepath.Join(dir, "b.jsonl"), []byte(makeLine("2026-01-01T00:00:00Z", 10)), 0600)
	_, e = Collect(s, a)
	if e != nil {
		t.Fatal(e)
	}
	var used float64
	if e = s.DB.QueryRow(`SELECT used_percent FROM limits`).Scan(&used); e != nil || used != 20 {
		t.Fatalf("%v %v", used, e)
	}
}

func TestCwd(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".codex")
	dir := filepath.Join(home, "sessions")
	os.MkdirAll(dir, 0700)
	s, e := store.Open(filepath.Join(root, "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a := config.Account{Home: home, ID: ".codex"}
	line := func(typ, payload string) string {
		return fmt.Sprintf(`{"timestamp":"2026-01-02T03:04:05Z","type":"%s","payload":%s}`+"\n", typ, payload)
	}
	usage := func(id string) string {
		return line("token_usage_record", fmt.Sprintf(`{"response_id":"%s","usage":{"output_tokens":1}}`, id))
	}
	path := filepath.Join(dir, "a.jsonl")
	os.WriteFile(path, []byte(line("session_meta", `{"cwd":"/w/start"}`)+usage("a")+line("turn_context", `{"model":"m","cwd":"/w/next"}`)+usage("b")), 0600)
	if _, e = Collect(s, a); e != nil {
		t.Fatal(e)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	f.WriteString(usage("c")) // 이어 읽어도 마지막 폴더를 기억한다
	f.Close()
	if _, e = Collect(s, a); e != nil {
		t.Fatal(e)
	}
	got := map[string]string{}
	rows, _ := s.DB.Query(`SELECT event_key,cwd FROM usage`)
	for rows.Next() {
		var k, c string
		rows.Scan(&k, &c)
		got[k] = c
	}
	rows.Close()
	if got["resp:a"] != "/w/start" || got["resp:b"] != "/w/next" || got["resp:c"] != "/w/next" {
		t.Fatalf("%v", got)
	}
}
