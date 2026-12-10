package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/EHWIYA/tokennori/internal/web"
	_ "github.com/lib/pq"
)

// PublishTimeout bounds one save. It runs after local alerts, so a sleeping
// database (free-tier cold start) only delays the cloud copy.
const PublishTimeout = 10 * time.Second

var ErrConfig = errors.New("클라우드 전송 설정이 올바르지 않아요")
var ErrPublish = errors.New("클라우드 스냅샷을 전송하지 못했어요")
var ErrInvalid = errors.New("snapshot invalid")

// ValidDatabaseURL accepts only a PostgreSQL URL that verifies the server certificate.
func ValidDatabaseURL(dsn string) bool {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || u.User == nil || u.User.Username() == "" || u.Fragment != "" {
		return false
	}
	_, hasPassword := u.User.Password()
	return hasPassword && u.Query().Get("sslmode") == "verify-full"
}

// Save validates a snapshot, re-encodes only the allowed fields and stores it.
// Older or conflicting observations are rejected by the store.
func Save(ctx context.Context, s SnapshotStore, body []byte, now time.Time) error {
	if len(body) == 0 || len(body) > web.MaxCloudBytes {
		return ErrInvalid
	}
	d, err := web.DecodeCloud(body)
	if err != nil || d.LastCollect == nil || d.GeneratedAt > now.Add(time.Minute).Unix() {
		return ErrInvalid
	}
	// Never persist untrusted bytes as-is.
	canonical, err := json.Marshal(d)
	if err != nil || len(canonical) > web.MaxCloudBytes {
		return ErrInvalid
	}
	return s.Put(ctx, *d.LastCollect, canonical)
}

// Publish makes one bounded attempt with the write-only database role.
// A later collector tick sends a new snapshot; an outage never queues private data on disk.
func Publish(ctx context.Context, dsn string, body []byte) error {
	if !ValidDatabaseURL(dsn) {
		return ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, PublishTimeout)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return ErrConfig
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := Save(ctx, PostgresWriter{DB: db}, body, time.Now()); err != nil {
		return ErrPublish
	}
	return nil
}
