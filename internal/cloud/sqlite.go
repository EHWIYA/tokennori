package cloud

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// SQLite is the local durable reference, not a Vercel filesystem adapter.
type SQLite struct{ db *sql.DB }

func OpenSQLite(path string) (*SQLite, error) {
	path, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = f.Close(); e != nil {
		return nil, e
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(`CREATE TABLE IF NOT EXISTS dashboard_latest(slot INTEGER PRIMARY KEY CHECK(slot=1), observed_at INTEGER NOT NULL, body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND 524288))`); e != nil {
		db.Close()
		return nil, e
	}
	return &SQLite{db}, nil
}
func (s *SQLite) Close() error { return s.db.Close() }
func (s *SQLite) Latest(ctx context.Context) ([]byte, error) {
	var b []byte
	e := s.db.QueryRowContext(ctx, `SELECT body FROM dashboard_latest WHERE slot=1`).Scan(&b)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, ErrMissing
	}
	return b, e
}
func (s *SQLite) Put(ctx context.Context, at int64, b []byte) error {
	var slot int
	e := s.db.QueryRowContext(ctx, `INSERT INTO dashboard_latest(slot,observed_at,body) VALUES(1,?,?)
 ON CONFLICT(slot) DO UPDATE SET observed_at=excluded.observed_at,body=excluded.body
 WHERE excluded.observed_at>dashboard_latest.observed_at OR
 (excluded.observed_at=dashboard_latest.observed_at AND excluded.body=dashboard_latest.body)
 RETURNING slot`, at, b).Scan(&slot)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrConflict
	}
	return e
}
