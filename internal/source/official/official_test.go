package official

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOfficial(t *testing.T) {
	now := time.Unix(1800000000, 0)
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var calls int
	var code int = 200
	body := `{"plan_type":"prolite","rate_limit":{"primary_window":{"used_percent":47,"limit_window_seconds":604800,"reset_at":1800001000}},"code_review_rate_limit":{"primary_window":{"used_percent":3,"limit_window_seconds":300,"reset_at":1800002000}}}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer fake-secret" || r.Header.Get("User-Agent") != "tokennori" || r.Header.Get("Accept") != "application/json" {
			t.Error("요청 헤더 오류")
		}
		if r.URL.Path == "/codex" && r.Header.Get("ChatGPT-Account-Id") != "fake-account" {
			t.Error("계정 헤더 오류")
		}
		if r.URL.Path == "/claude" && r.Header.Get("anthropic-beta") != "oauth-2025-04-20" {
			t.Error("Claude 헤더 오류")
		}
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	})
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec.Result(), nil
	})}
	c := Client{CodexURL: "https://test.invalid/codex", ClaudeURL: "https://test.invalid/claude", HTTP: client, Now: func() time.Time { return now }}
	a := config.Account{Home: dir, ID: "account"}
	auth := `{"tokens":{"access_token":"fake-secret","account_id":"fake-account"}}`
	path := filepath.Join(dir, "auth.json")
	if err = os.WriteFile(path, []byte(auth), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := c.Collect(s, "codex", a, false)
	if err != nil || r.Count != 2 || r.Message != "" {
		t.Fatalf("%+v %v", r, err)
	}
	var mins, reset int64
	var used float64
	var plan string
	if err = s.DB.QueryRow(`SELECT window_minutes,used_percent,resets_at,plan_type FROM limits WHERE limit_id='codex' AND window='primary'`).Scan(&mins, &used, &reset, &plan); err != nil || mins != 10080 || used != 47 || reset != 1800001000 || plan != "prolite" {
		t.Fatalf("저장 오류 %d %v %d %s %v", mins, used, reset, plan, err)
	}
	r, err = c.Collect(s, "codex", a, false)
	if err != nil || !r.Skipped || calls != 1 {
		t.Fatal(r, err, calls)
	}
	for _, tc := range []struct {
		code       int
		body, want string
	}{{401, "fake-secret", "CLI"}, {403, "fake-secret", "권한"}, {200, "{}", "한도 없음"}, {429, "fake-secret", "조회 제한"}, {500, "fake-secret", "HTTP 500"}, {200, "잘못된 JSON", "응답 해석 실패"}} {
		code = tc.code
		body = tc.body
		r, err = c.Collect(s, "codex", a, true)
		if err != nil || !strings.Contains(r.Message, tc.want) || strings.Contains(r.Message, "fake-secret") {
			t.Fatal(r, err)
		}
		var meta string
		if err = s.DB.QueryRow(`SELECT value FROM meta WHERE key='official_status:codex:account'`).Scan(&meta); err != nil || strings.Contains(meta, "fake-secret") {
			t.Fatal("meta 오류")
		}
	}
	if err = s.DB.QueryRow(`SELECT used_percent FROM limits WHERE limit_id='codex'`).Scan(&used); err != nil || used != 47 {
		t.Fatal("기존 한도 손상")
	}
	after, _ := os.ReadFile(path)
	if string(after) != auth {
		t.Fatal("로그인 파일 변경")
	}
	code = 200
	body = `{"five_hour":{"utilization":21,"resets_at":"2026-11-24T12:40:00Z"},"seven_day":{"utilization":46,"resets_at":"2026-11-24T15:00:00Z"},"seven_day_opus":null,"seven_day_sonnet":{"utilization":3,"resets_at":"2026-11-24T15:00:00Z"},"extra_usage":{"utilization":10,"resets_at":"2026-11-24T15:00:00Z"}}`
	cred := filepath.Join(dir, ".credentials.json")
	os.WriteFile(cred, []byte(fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"fake-secret","expiresAt":%d}}`, now.Add(time.Hour).UnixMilli())), 0600)
	r, err = c.Collect(s, "claude", a, true)
	if err != nil || r.Count != 3 {
		t.Fatal(r, err)
	}
	if err = s.DB.QueryRow(`SELECT window_minutes,used_percent FROM limits WHERE source='claude' AND limit_id='sonnet' AND window='seven_day'`).Scan(&mins, &used); err != nil || mins != 10080 || used != 3 {
		t.Fatal(mins, used, err)
	}
	os.WriteFile(cred, []byte(fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"fake-secret","expiresAt":%d}}`, now.Add(-time.Hour).UnixMilli())), 0600)
	before := calls
	r, err = c.Collect(s, "claude", a, true)
	if err != nil || !strings.Contains(r.Message, "로그인 만료") || calls != before {
		t.Fatal(r, err)
	}
	// 만료된 가짜 JWT를 실행 중에 만든다(비밀값 검사가 문자열 그대로의 토큰 모양을 막기 때문).
	expired := "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"exp":1}`)) + ".fake"
	os.WriteFile(path, []byte(`{"tokens":{"access_token":"`+expired+`"}}`), 0600)
	r, err = c.Collect(s, "codex", a, true)
	if err != nil || !strings.Contains(r.Message, "로그인 만료") || calls != before {
		t.Fatal(r, err)
	}
	os.Remove(path)
	r, err = c.Collect(s, "codex", a, true)
	if err != nil || r.Message != "확인 불가: 로그인 파일 없음" || calls != before {
		t.Fatal(r, err)
	}
}

func TestFailureEpisode(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"tokens":{"access_token":"fake"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	a := config.Account{ID: "a", Home: dir, Name: "계정 A"}
	now := time.Unix(1800000000, 0)
	code := 0
	c := Client{Now: func() time.Time { return now }, HTTP: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		if code == 0 {
			return nil, fmt.Errorf("시험 연결 실패")
		}
		w := httptest.NewRecorder()
		w.WriteHeader(code)
		fmt.Fprint(w, `{"rate_limit":{"primary_window":{"used_percent":20,"limit_window_seconds":300,"reset_at":1800003000}}}`)
		return w.Result(), nil
	})}}
	cfg := config.Config{Codex: []config.Account{a}}
	for _, tc := range []struct {
		code  int
		want  string
		since int64
	}{{-1, "첫 공식 조회 대기", 0}, {0, "네트워크", 1800000000}, {429, "조회 제한", 1800000000}, {200, "", 0}, {401, "CLI", 1800000900}} {
		code = tc.code
		if code >= 0 {
			if _, err = c.Collect(s, "codex", a, true); err != nil {
				t.Fatal(err)
			}
		}
		d, err := web.Build(s.DB, cfg, now)
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == "" {
			if len(d.Failures) != 0 {
				t.Fatal("회복 누락")
			}
		} else if len(d.Failures) != 1 || d.Failures[0].Since != tc.since || !strings.Contains(d.Failures[0].Message, tc.want) || (code == 0 || code == 429) && strings.Contains(d.Failures[0].Message, "CLI") {
			t.Fatal(code, d.Failures)
		}
		if code >= 0 {
			now = now.Add(5 * time.Minute)
		}
	}
}
