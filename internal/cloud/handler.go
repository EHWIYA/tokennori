// Package cloud implements the protected, single-snapshot viewer contract.
package cloud

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/EHWIYA/tokennori/internal/web"
)

const ReadPath = "/api/dashboard"
const WritePath = "/api/snapshot"

var ErrMissing = errors.New("snapshot missing")
var ErrConflict = errors.New("snapshot conflict")

type SnapshotStore interface {
	// Put atomically rejects older or conflicting observations, accepts identical retries.
	Put(context.Context, int64, []byte) error
	Latest(context.Context) ([]byte, error)
}

type Handler struct {
	Store       SnapshotStore
	WriterToken string
	// Provided by the hosting adapter, based on verified deployment-level identity.
	// Never wire this to an unverified request header. Nil denies all viewer routes.
	AllowViewer func(*http.Request) bool
	Now         func() time.Time
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.URL.Path == WritePath {
		h.write(w, r)
		return
	}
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

func (h Handler) write(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	want := sha256.Sum256([]byte("Bearer " + h.WriterToken))
	if !validToken(h.WriterToken) || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		w.WriteHeader(401)
		return
	}
	if h.Store == nil {
		w.WriteHeader(503)
		return
	}
	content, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || content != "application/json" || strings.TrimSpace(r.Header.Get("Content-Encoding")) != "" {
		w.WriteHeader(415)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, web.MaxCloudBytes))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			w.WriteHeader(413)
		} else {
			w.WriteHeader(400)
		}
		return
	}
	d, err := web.DecodeCloud(body)
	now := time.Now
	if h.Now != nil {
		now = h.Now
	}
	if err != nil || d.GeneratedAt > now().Add(time.Minute).Unix() {
		w.WriteHeader(400)
		return
	}
	// Re-encode validated fields; never persist untrusted request bytes.
	canonical, err := json.Marshal(d)
	if err != nil || len(canonical) > web.MaxCloudBytes {
		w.WriteHeader(400)
		return
	}
	switch err = h.Store.Put(r.Context(), *d.LastCollect, canonical); {
	case errors.Is(err, ErrConflict):
		w.WriteHeader(409)
	case err != nil:
		w.WriteHeader(503)
	default:
		w.WriteHeader(204)
	}
}
