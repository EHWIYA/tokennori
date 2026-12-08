package web

import "bytes"

// CloudAsset exposes only the shared dashboard and required static assets. In particular,
// neither the NAS service worker nor any data file is available on the hosted origin.
func CloudAsset(path string) ([]byte, string, bool) {
	switch path {
	case "/", "/index.html":
		return bytes.Replace(page, []byte(`<html lang="ko">`), []byte(`<html lang="ko" data-cloud>`), 1), "text/html; charset=utf-8", true
	case "/manifest.json":
		return cloudAsset(path, "application/manifest+json")
	case "/badge.js":
		return cloudAsset(path, "text/javascript; charset=utf-8")
	case "/apple-touch-icon.png", "/icon-192.png", "/icon-512.png":
		return cloudAsset(path, "image/png")
	}
	return nil, "", false
}

func cloudAsset(path, typ string) ([]byte, string, bool) {
	b, err := assets.ReadFile("assets" + path)
	return b, typ, err == nil
}
