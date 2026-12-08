package handler

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"time"

	"github.com/EHWIYA/tokennori/internal/cloud"
	_ "github.com/lib/pq"
)

// Write-only receiver: never enables a viewer or serves an asset.
func Handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Tokennori-Ingest", "write-only-v1")
	if r.URL.Path != cloud.WritePath || r.URL.RawQuery != "" || os.Getenv("VERCEL_ENV") != "production" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	dsn, key := os.Getenv("TOKENNORI_DATABASE_URL"), os.Getenv("TOKENNORI_CLOUD_WRITE_TOKEN")
	if dsn == "" || key == "" {
		w.WriteHeader(503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer db.Close()
	h := cloud.Handler{Store: cloud.PostgresWriter{DB: db}, WriterToken: key}
	h.ServeHTTP(w, r.WithContext(ctx))
}
