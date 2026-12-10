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

// The only Vercel project. It must stay behind Vercel All Deployments protection.
// It only reads; the NAS collector writes to the database with a separate write-only role.
func Handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	dsn := os.Getenv("TOKENNORI_DATABASE_URL")
	if os.Getenv("VERCEL_ENV") != "production" || dsn == "" {
		http.NotFound(w, r)
		return
	}
	paths := map[string]string{"home": "/", "dashboard": "/api/dashboard", "manifest": "/manifest.json", "badge": "/badge.js", "apple": "/apple-touch-icon.png", "icon192": "/icon-192.png", "icon512": "/icon-512.png"}
	path, ok := paths[r.URL.Query().Get("asset")]
	if !ok {
		http.NotFound(w, r)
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
	req := r.Clone(ctx)
	req.URL.Path = path
	h := cloud.Handler{Store: cloud.Postgres{DB: db}, AllowViewer: func(*http.Request) bool { return true }}
	h.ServeHTTP(w, req)
}
