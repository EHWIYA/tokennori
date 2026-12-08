package cloud

import (
	"bytes"
	"context"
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
	token := strings.Repeat("w", 32)
	h := func() http.Handler {
		return Handler{Store: db, WriterToken: token, AllowViewer: func(r *http.Request) bool { return r.Header.Get("X-Test-Viewer") == "synthetic" }, Now: func() time.Time { return now.Add(time.Hour) }}
	}
	request := func(method, path string, b []byte, writer, viewer bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if writer {
			req.Header.Set("Authorization", "Bearer "+token)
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
	request("POST", WritePath, first, false, true, 401)
	request("POST", WritePath, []byte(`{"raw":"synthetic"}`), true, false, 400)
	request("POST", WritePath, make([]byte, web.MaxCloudBytes+1), true, false, 413)
	tls := httptest.NewTLSServer(h())
	defer tls.Close()
	p := Publisher{URL: tls.URL + WritePath, Token: token, client: tls.Client()}
	if err := p.Send(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	request("POST", WritePath, first, true, false, 204)
	request("POST", WritePath, next, true, false, 204)
	request("POST", WritePath, first, true, false, 409)
	request("POST", WritePath, conflict, true, false, 409)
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

func TestTransportDoesNotFollowRedirectOrRetry(t *testing.T) {
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != WritePath || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("x", 32) {
			t.Error("unexpected request")
			return
		}
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(307)
	}))
	defer server.Close()
	p := Publisher{URL: server.URL + WritePath, Token: strings.Repeat("x", 32), client: server.Client()}
	if p.Send(context.Background(), []byte(`{}`)) == nil || calls != 1 {
		t.Fatalf("wanted one unsuccessful attempt, got %d", calls)
	}
}
