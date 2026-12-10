package cloud

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/demo"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
	"github.com/lib/pq"
)

func TestProtectedSnapshotLifecycle(t *testing.T) {
	now := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	local, err := store.Open(filepath.Join(t.TempDir(), "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	if err = demo.Seed(local, now); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("p", 32)
	build := func(at time.Time, key string) []byte {
		t.Helper()
		b, e := web.BuildCloud(local.DB, demo.Config(), at, key)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	first := build(now, key)
	if err = local.SetMeta("last_collect", strconv.FormatInt(now.Add(5*time.Minute).Unix(), 10)); err != nil {
		t.Fatal(err)
	}
	next := build(now.Add(5*time.Minute), key)
	conflict := build(now.Add(5*time.Minute), strings.Repeat("q", 32))
	path := filepath.Join(t.TempDir(), "viewer.db")
	db, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	h := func() http.Handler {
		return Handler{Store: db, AllowViewer: func(r *http.Request) bool { return r.Header.Get("X-Test-Viewer") == "synthetic" }}
	}
	request := func(method, path string, b []byte, auth, viewer bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.Header.Set("Authorization", "Bearer "+strings.Repeat("w", 32))
		}
		if viewer {
			req.Header.Set("X-Test-Viewer", "synthetic")
		}
		rr := httptest.NewRecorder()
		h().ServeHTTP(rr, req)
		if rr.Code != want || !strings.Contains(rr.Header().Get("Cache-Control"), "no-store") || rr.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("%s %s: %d want %d", method, path, rr.Code, want)
		}
		return rr
	}
	request("GET", "/", nil, false, false, 403)
	request("GET", ReadPath, nil, true, true, 403)
	request("GET", ReadPath, nil, false, true, 404)
	// The hosted viewer has no write route, with or without a token.
	request("POST", "/api/snapshot", first, true, false, 403)
	request("POST", "/api/snapshot", first, false, true, 405)
	request("POST", ReadPath, first, false, true, 405)
	ctx, at := context.Background(), now.Add(time.Hour)
	save := func(b []byte, want error) {
		t.Helper()
		if err := Save(ctx, db, b, at); !errors.Is(err, want) {
			t.Fatalf("save: %v want %v", err, want)
		}
	}
	save([]byte(`{"raw":"synthetic"}`), ErrInvalid)
	save(make([]byte, web.MaxCloudBytes+1), ErrInvalid)
	save(nil, ErrInvalid)
	if err := Save(ctx, db, next, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("future snapshot accepted: %v", err)
	}
	save(first, nil)
	save(first, nil) // identical retry
	save(next, nil)
	save(first, ErrConflict)
	save(conflict, ErrConflict)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	rr := request("GET", ReadPath, nil, false, true, 200)
	if !bytes.Equal(rr.Body.Bytes(), next) {
		t.Fatal("latest snapshot did not survive reopening")
	}
	page := request("GET", "/", nil, false, true, 200)
	if !strings.Contains(page.Body.String(), "data-cloud") {
		t.Fatal("missing cloud mode")
	}
	request("GET", "/data.json", nil, false, true, 404)
	request("GET", "/sw.js", nil, false, true, 404)
	request("GET", "/manifest.json", nil, false, true, 200)
}

func TestValidDatabaseURL(t *testing.T) {
	for dsn, want := range map[string]bool{
		"postgresql://writer:secret@example.com/app?sslmode=verify-full":    true,
		"postgres://writer:secret@example.com:5432/app?sslmode=verify-full": true,
		"postgresql://writer:secret@example.com/app?sslmode=require":        false,
		"postgresql://writer:secret@example.com/app":                        false,
		"postgresql://writer@example.com/app?sslmode=verify-full":           false,
		"postgresql://example.com/app?sslmode=verify-full":                  false,
		"https://writer:secret@example.com/app?sslmode=verify-full":         false,
		"": false,
	} {
		if ValidDatabaseURL(dsn) != want {
			t.Errorf("%q: want %v", dsn, want)
		}
	}
	if err := Publish(context.Background(), "postgresql://example.com/app", []byte(`{}`)); !errors.Is(err, ErrConfig) {
		t.Fatalf("invalid URL must not connect: %v", err)
	}
}

func TestPublishReportsReasonWithoutAddress(t *testing.T) {
	now := time.Now()
	local, err := store.Open(filepath.Join(t.TempDir(), "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	if err = demo.Seed(local, now); err != nil {
		t.Fatal(err)
	}
	body, err := web.BuildCloud(local.DB, demo.Config(), now, strings.Repeat("p", 32))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err = Publish(context.Background(), "postgresql://writer:fixture@127.0.0.1:1/app?sslmode=verify-full", body)
	if !errors.Is(err, ErrPublish) || !strings.Contains(err.Error(), "(접속 실패)") || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "fixture") {
		t.Fatalf("unexpected error: %v", err)
	}
	if time.Since(start) < time.Second {
		t.Fatal("connection failure must be retried once")
	}
	for err, want := range map[error]string{ErrInvalid: "집계 검증 실패", ErrConflict: "같은 시각의 다른 집계", context.DeadlineExceeded: "시간 초과", &pq.Error{Code: "57P01"}: "DB 오류 57P01"} {
		if got := publishReason(err); got != want {
			t.Errorf("%v: %q", err, got)
		}
	}
}
