// Package testhttp는 가짜 HTTP 요청을 포트를 열지 않고 시험 핸들러에 전달한다.
package testhttp

import (
	"net/http"
	"net/http/httptest"
)

type transport struct{ handler http.Handler }

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	w := httptest.NewRecorder()
	t.handler.ServeHTTP(w, r)
	return w.Result(), nil
}
func Client(h http.Handler) *http.Client { return &http.Client{Transport: transport{h}} }
