package hermes

import (
	"database/sql"
	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollect(t *testing.T) {
	h := t.TempDir()
	path := filepath.Join(h, "state.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	_, e = db.Exec(`PRAGMA journal_mode=WAL; CREATE TABLE session_model_usage(session_id TEXT, model TEXT, billing_provider TEXT, billing_base_url TEXT, billing_mode TEXT, task TEXT, input_tokens INTEGER, output_tokens INTEGER, cache_read_tokens INTEGER, cache_write_tokens INTEGER, reasoning_tokens INTEGER, last_seen REAL); INSERT INTO session_model_usage VALUES('s1','m','p','','','',1,2,3,4,5,1000),('s2','m','','','','',6,7,8,9,10,1001)`)
	if e != nil {
		t.Fatal(e)
	}
	s, e := store.Open(filepath.Join(h, "out.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a := config.Account{Home: h, ID: "test"}
	r, e := Collect(s, a)
	if e != nil || r.Added != 2 || r.Rows != 2 || len(r.Errors) != 0 {
		t.Fatalf("%+v %v", r, e)
	}
	_, e = db.Exec(`UPDATE session_model_usage SET input_tokens=20,last_seen=1100 WHERE session_id='s1'`)
	if e != nil {
		t.Fatal(e)
	}
	r, e = Collect(s, a)
	if e != nil || r.Added != 0 || r.Rows != 2 {
		t.Fatalf("%+v %v", r, e)
	}
	var n int
	if e = s.DB.QueryRow(`SELECT input FROM usage WHERE account='test:p'`).Scan(&n); e != nil || n != 20 {
		t.Fatalf("%d %v", n, e)
	}
	if e = s.DB.QueryRow(`SELECT count(*) FROM usage WHERE account='test:보조'`).Scan(&n); e != nil || n != 1 {
		t.Fatalf("%d %v", n, e)
	}
	if e = db.QueryRow(`SELECT count(*) FROM session_model_usage WHERE input_tokens IN (20,6)`).Scan(&n); e != nil || n != 2 {
		t.Fatalf("%d %v", n, e)
	}
}
func TestUnavailable(t *testing.T) {
	h := t.TempDir()
	s, e := store.Open(filepath.Join(h, "out.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a := config.Account{Home: filepath.Join(h, "missing"), ID: "x"}
	r, e := Collect(s, a)
	if e != nil || len(r.Errors) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	a.Home = filepath.Join(h, "bad")
	os.Mkdir(a.Home, 0700)
	db, e := sql.Open("sqlite", filepath.Join(a.Home, "state.db"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`CREATE TABLE session_model_usage(session_id TEXT)`)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	r, e = Collect(s, a)
	if e != nil || len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Error(), "표 구조가 바뀜") {
		t.Fatalf("%+v %v", r, e)
	}
}

func TestCwd(t *testing.T) {
	h := t.TempDir()
	db, e := sql.Open("sqlite", filepath.Join(h, "state.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	_, e = db.Exec(`CREATE TABLE session_model_usage(session_id TEXT, model TEXT, billing_provider TEXT, billing_base_url TEXT, billing_mode TEXT, task TEXT, input_tokens INTEGER, output_tokens INTEGER, cache_read_tokens INTEGER, cache_write_tokens INTEGER, reasoning_tokens INTEGER, last_seen REAL); CREATE TABLE sessions(id TEXT, model TEXT, billing_provider TEXT, input_tokens INTEGER, output_tokens INTEGER, last_seen REAL, cwd TEXT); INSERT INTO session_model_usage VALUES('s1','m','p','','','',1,2,3,4,5,1000),('s2','m','p','','','',1,2,3,4,5,1001); INSERT INTO sessions VALUES('s1','x','y',9,9,9,'/w/one')`)
	if e != nil {
		t.Fatal(e)
	}
	s, e := store.Open(filepath.Join(h, "out.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	r, e := Collect(s, config.Account{Home: h, ID: "t"})
	if e != nil || r.Added != 2 || len(r.Errors) != 0 {
		t.Fatalf("%+v %v", r, e)
	}
	var one, two string
	s.DB.QueryRow(`SELECT cwd FROM usage WHERE event_key LIKE 's1|%'`).Scan(&one)
	s.DB.QueryRow(`SELECT cwd FROM usage WHERE event_key LIKE 's2|%'`).Scan(&two)
	if one != "/w/one" || two != "" {
		t.Fatalf("%q %q", one, two)
	}
}
