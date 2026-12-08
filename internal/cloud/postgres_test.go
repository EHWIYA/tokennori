package cloud

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"

	"github.com/lib/pq"
)

func TestPostgresSnapshot(t *testing.T) {
	dsn := os.Getenv("TOKENNORI_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("requires disposable Postgres")
	}
	open := func() *sql.DB {
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open()
	if _, err := db.Exec(PostgresSchema); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s := Postgres{DB: db}
	if _, err := s.Latest(ctx); !errors.Is(err, ErrMissing) {
		t.Fatalf("empty: %v", err)
	}
	for _, tc := range []struct {
		at       int64
		body     string
		conflict bool
	}{{20, "first", false}, {20, "first", false}, {21, "new", false}, {20, "old", true}, {21, "different", true}} {
		err := s.Put(ctx, tc.at, []byte(tc.body))
		if (tc.conflict && !errors.Is(err, ErrConflict)) || (!tc.conflict && err != nil) {
			t.Fatalf("write %d: %v", tc.at, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := (Postgres{DB: open()}).Latest(ctx)
	if err != nil || string(b) != "new" {
		t.Fatalf("reopen: %q %v", b, err)
	}
}

func TestPostgresWriteRole(t *testing.T) {
	dsn := os.Getenv("TOKENNORI_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("requires disposable Postgres")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("write_role.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{PostgresSchema, `CREATE ROLE tokennori_writer; CREATE ROLE tokennori_viewer`, string(migration), `SET ROLE tokennori_writer`} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	w := PostgresWriter{DB: db}
	if err := w.Put(ctx, 100, []byte("role-fixture")); err != nil {
		t.Fatal(err)
	}
	if err := w.Put(ctx, 100, []byte("role-fixture")); err != nil {
		t.Fatal(err)
	}
	if err := w.Put(ctx, 99, []byte("old")); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale: %v", err)
	}
	denied := func(q string) {
		t.Helper()
		_, err := db.Exec(q)
		var pe *pq.Error
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Fatalf("want permission denied, got %v", err)
		}
	}
	denied(`SELECT body FROM public.dashboard_latest`)
	if _, err := db.Exec(`SET ROLE tokennori_viewer`); err != nil {
		t.Fatal(err)
	}
	b, err := (Postgres{DB: db}).Latest(ctx)
	if err != nil || string(b) != "role-fixture" {
		t.Fatalf("viewer read: %q %v", b, err)
	}
	denied(`SELECT tokennori_io.put_snapshot(101, '\x01')`)
}
