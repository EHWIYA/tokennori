package cloudsnapshot

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestDemoSnapshotRoundTrip(t *testing.T) {
	demo := buildDemo(t, "Hermes")
	snapshot, err := FromDashboard(demo)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "snapshots.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(Schema); err != nil {
		t.Fatal(err)
	}
	h := testAPI(t, db)
	expect(t, h, http.MethodGet, "viewer", nil, 404)
	expect(t, h, http.MethodPost, "writer", payload, 204)
	expect(t, h, http.MethodPost, "writer", payload, 204)
	snapshot.CollectedAt--
	older, _ := json.Marshal(snapshot)
	expect(t, h, http.MethodPost, "writer", older, 204)
	snapshot.CollectedAt++
	changed := snapshot.Accounts[0].Usage["today"]
	changed.Total.Output++
	snapshot.Accounts[0].Usage["today"] = changed
	conflict, _ := json.Marshal(snapshot)
	expect(t, h, http.MethodPost, "writer", conflict, 409)
	var count int
	if err := db.QueryRow("SELECT count(*) FROM dashboard_snapshot").Scan(&count); err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db2, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	got := expect(t, testAPI(t, db2), http.MethodGet, "viewer", nil, 200)
	if !bytes.Equal(got.Bytes(), payload) {
		t.Fatal("snapshot was not preserved")
	}
	snapshot.CollectedAt++
	newer, _ := json.Marshal(snapshot)
	expect(t, testAPI(t, db2), http.MethodPost, "writer", newer, 204)
	if !bytes.Equal(expect(t, testAPI(t, db2), http.MethodGet, "viewer", nil, 200).Bytes(), newer) {
		t.Fatal("newer snapshot was not saved")
	}
	for i, a := range demo.Accounts {
		for p, u := range a.Usage {
			if i == 0 && p == "today" {
				continue
			}
			if snapshot.Accounts[i].Usage[p].Total != u.Total {
				t.Fatal("period totals changed")
			}
		}
	}
}

func TestProjectionDropsPrivateFields(t *testing.T) {
	demo := buildDemo(t, "Hermes")
	demo.Accounts[0].Name = "private-alias-marker"
	u := demo.Accounts[0].Usage["today"]
	u.Rows[0].Tool = "private-tool-marker"

	demo.Accounts[0].Usage["today"].Rows[0].Model = "private-model-marker"
	s, err := FromDashboard(demo)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("private-")) || bytes.Contains(data, []byte(`"lookup_failures"`)) {
		t.Fatal("private fields were exported")
	}
	for _, p := range periods {
		if s.Accounts[0].Usage[p].Total != demo.Accounts[0].Usage[p].Total {
			t.Fatalf("%s: total changed", p)
		}
	}
	if len(s.Accounts[0].Usage["30d"].Tools) == 0 {
		t.Fatal("tool totals missing")
	}
}

func TestProjectionDoesNotUseDisplayLabelsAsSource(t *testing.T) {
	d := buildDemo(t, "Hermes")
	d.Accounts[0].Usage["today"].SourceCounts = nil
	if _, err := FromDashboard(d); err == nil {
		t.Fatal("expected missing source aggregates to be rejected")
	}
}

func TestAccessAndInput(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "snap.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(Schema); err != nil {
		t.Fatal(err)
	}
	h := testAPI(t, db)
	for _, tc := range []struct {
		method, role, body string
		code               int
	}{
		{http.MethodGet, "", "", 401}, {http.MethodGet, "writer", "", 401},
		{http.MethodPost, "viewer", "{}", 401}, {http.MethodPost, "", "{}", 401},
		{http.MethodPost, "writer", `{"version":1,"last_collect":10,"accounts":[],"raw_log":"private"}`, 400},
		{http.MethodPost, "writer", `{"version":1,"last_collect":10,"accounts":[]} {}`, 400},
		{http.MethodPost, "writer", `{"version":1,"last_collect":10,"accounts":[{"id":1,"usage":{"today":{"tools":{"private-project":{}}},"7d":{},"30d":{}}}]}`, 400},
		{http.MethodPost, "writer", strings.Repeat(" ", 1<<20), 413},
		{http.MethodGet, "viewer", "", 404},
	} {
		t.Run(tc.method+tc.role+http.StatusText(tc.code), func(t *testing.T) { expect(t, h, tc.method, tc.role, []byte(tc.body), tc.code) })
	}
}

func testAPI(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	h, err := NewHandler(db, "fixture-writer", func(r *http.Request) bool { return r.Header.Get("X-Fixture-Session") == "viewer" })
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func expect(t *testing.T, h http.Handler, method, role string, body []byte, status int) *bytes.Buffer {
	t.Helper()
	r := httptest.NewRequest(method, "/api/snapshot", bytes.NewReader(body))
	if role == "writer" {
		r.Header.Set("Authorization", "Bearer fixture-writer")
	} else if role == "viewer" {
		r.Header.Set("X-Fixture-Session", "viewer")
	}
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: status=%d want=%d body=%s", method, role, w.Code, status, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("response may be cached")
	}
	return w.Body
}
