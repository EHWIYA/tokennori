// Package cloud implements the protected, single-snapshot viewer contract.
// The viewer only reads; the collector writes straight to the database with a write-only role.
package cloud

import (
	"context"
	"errors"
	"net/http"

	"github.com/EHWIYA/tokennori/internal/web"
)

const ReadPath = "/api/dashboard"

var ErrMissing = errors.New("snapshot missing")
var ErrConflict = errors.New("snapshot conflict")

type SnapshotStore interface {
	// Put atomically rejects older or conflicting observations, accepts identical retries.
	Put(context.Context, int64, []byte) error
	Latest(context.Context) ([]byte, error)
}

type Handler struct {
	Store SnapshotStore
	// Provided by the hosting adapter, based on verified deployment-level identity.
	// Never wire this to an unverified request header. Nil denies all viewer routes.
	AllowViewer func(*http.Request) bool
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if h.AllowViewer == nil || r.Header.Get("Authorization") != "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" || !h.AllowViewer(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == ReadPath {
		if h.Store == nil {
			w.WriteHeader(503)
			return
		}
		body, err := h.Store.Latest(r.Context())
		switch {
		case errors.Is(err, ErrMissing):
			w.WriteHeader(404)
			return
		case err != nil:
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
		return
	}
	body, typ, ok := web.CloudAsset(r.URL.Path)
	if !ok {
		w.WriteHeader(404)
		return
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self'; manifest-src 'self'; connect-src 'self'; worker-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
}
