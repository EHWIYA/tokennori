package cloudsnapshot

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
)

// Schema는 운영 서비스가 아닌 별도 조회 저장소에만 적용한다.
const Schema = `CREATE TABLE IF NOT EXISTS dashboard_snapshot (
 id INTEGER PRIMARY KEY CHECK (id = 1),
 collected_at BIGINT NOT NULL CHECK (collected_at > 0),
 payload TEXT NOT NULL
);`

const maxBody = 128 << 10

// NewHandler는 단일 수집기의 최신 스냅샷을 저장한다. canView는 신뢰할 수 있는
// 서버측 세션 검증 함수여야 한다. 브라우저가 직접 붙일 수 있는 헤더를 믿으면 안 된다.
func NewHandler(db *sql.DB, writerKey string, canView func(*http.Request) bool) (http.Handler, error) {
	if db == nil || strings.TrimSpace(writerKey) == "" || canView == nil {
		return nil, errors.New("저장소와 읽기·쓰기 인증이 필요함")
	}
	key := sha256.Sum256([]byte("Bearer " + writerKey))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodGet:
			if !canView(r) {
				http.Error(w, "unauthorized", 401)
				return
			}
			var payload string
			err := db.QueryRowContext(r.Context(), `SELECT payload FROM dashboard_snapshot WHERE id=1`).Scan(&payload)
			if errors.Is(err, sql.ErrNoRows) {
				http.Error(w, "no snapshot", 404)
				return
			}
			if err != nil {
				http.Error(w, "storage unavailable", 503)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = io.WriteString(w, payload)
		case http.MethodPost:
			got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
			if subtle.ConstantTimeCompare(got[:], key[:]) != 1 {
				http.Error(w, "unauthorized", 401)
				return
			}
			ingest(w, r, db)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", 405)
		}
	}), nil
}

func ingest(w http.ResponseWriter, r *http.Request, db *sql.DB) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected application/json", 415)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	var sizeErr *http.MaxBytesError
	if errors.As(err, &sizeErr) {
		http.Error(w, "snapshot too large", 413)
		return
	}
	if err != nil {
		http.Error(w, "invalid body", 400)
		return
	}
	var s Snapshot
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&s) != nil || dec.Decode(new(any)) != io.EOF || !s.valid() {
		http.Error(w, "invalid snapshot", 400)
		return
	}
	payload, err := json.Marshal(s)
	if err != nil {
		http.Error(w, "invalid snapshot", 400)
		return
	}
	ctx := r.Context()
	result, err := db.ExecContext(ctx, `INSERT INTO dashboard_snapshot(id,collected_at,payload) VALUES (1,$1,$2)
 ON CONFLICT (id) DO UPDATE SET collected_at=excluded.collected_at,payload=excluded.payload
 WHERE excluded.collected_at > dashboard_snapshot.collected_at`, s.CollectedAt, string(payload))
	if err != nil {
		http.Error(w, "storage unavailable", 503)
		return
	}
	changed, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "storage unavailable", 503)
		return
	}
	if changed == 0 {
		var at int64
		var existing string
		if err := db.QueryRowContext(ctx, `SELECT collected_at,payload FROM dashboard_snapshot WHERE id=1`).Scan(&at, &existing); err != nil {
			http.Error(w, "storage unavailable", 503)
			return
		}
		if at == s.CollectedAt && existing != string(payload) {
			http.Error(w, "conflicting snapshot", 409)
			return
		}
	}
	w.WriteHeader(204)
}
