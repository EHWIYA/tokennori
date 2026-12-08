package cloud

import (
	"context"
	"database/sql"
	"errors"
)

const PostgresSchema = `CREATE TABLE IF NOT EXISTS dashboard_latest (
 slot integer PRIMARY KEY CHECK (slot=1),
 observed_at bigint NOT NULL CHECK (observed_at>0),
 body bytea NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 524288)
)`

// Postgres uses the existing table created by a separate migration.
// The database connection and its driver are owned by the caller.
type Postgres struct{ DB *sql.DB }

// PostgresWriter uses the restricted writer role; that role has no table read privilege.
type PostgresWriter struct{ DB *sql.DB }

func (s PostgresWriter) Latest(context.Context) ([]byte, error) { return nil, ErrMissing }

func (s PostgresWriter) Put(ctx context.Context, at int64, body []byte) error {
	var saved bool
	if err := s.DB.QueryRowContext(ctx, `SELECT tokennori_io.put_snapshot($1,$2)`, at, body).Scan(&saved); err != nil {
		return err
	}
	if !saved {
		return ErrConflict
	}
	return nil
}

func (s Postgres) Latest(ctx context.Context) ([]byte, error) {
	var b []byte
	err := s.DB.QueryRowContext(ctx, `SELECT body FROM dashboard_latest WHERE slot=1`).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMissing
	}
	return b, err
}

func (s Postgres) Put(ctx context.Context, at int64, b []byte) error {
	var slot int
	err := s.DB.QueryRowContext(ctx, `INSERT INTO dashboard_latest(slot,observed_at,body) VALUES(1,$1,$2)
 ON CONFLICT(slot) DO UPDATE SET observed_at=excluded.observed_at,body=excluded.body
 WHERE excluded.observed_at>dashboard_latest.observed_at OR
 (excluded.observed_at=dashboard_latest.observed_at AND excluded.body=dashboard_latest.body)
 RETURNING slot`, at, b).Scan(&slot)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	return err
}
