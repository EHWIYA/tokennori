// 패키지 official은 로그인 정보를 변경하지 않고 공식 한도를 읽는다.
package official

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

const codexURL = "https://chatgpt.com/backend-api/wham/usage"
const claudeURL = "https://api.anthropic.com/api/oauth/usage"

type Status struct {
	Since   int64  `json:"since,omitempty"`
	At      int64  `json:"at"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}
type Result struct {
	Count   int
	Skipped bool
	Message string
}

// Client의 URL은 테스트에서만 지정한다. 설정 파일에는 노출하지 않는다.
type Client struct {
	CodexURL, ClaudeURL string
	HTTP                *http.Client
	Now                 func() time.Time
}

func (c Client) Collect(s *store.Store, source string, a config.Account, force bool) (Result, error) {
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	ts := now.Unix()
	key := "official:" + source + ":" + a.ID
	var old string
	err := s.DB.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&old)
	if err != nil && err != sql.ErrNoRows {
		return Result{}, err
	}
	last, _ := strconv.ParseInt(old, 10, 64)
	if !force && last > 0 && ts >= last && ts-last < 240 {
		return Result{Skipped: true}, nil
	}
	result := Result{}
	limits, msg := c.fetch(source, a, now)
	result.Message = msg
	tx, err := s.DB.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	for _, l := range limits {
		if err := store.ObservePeriod(tx, l); err != nil {
			return result, err
		}
		updated, e := store.PutLimit(tx, l)
		if e != nil {
			return result, e
		}
		if updated {
			result.Count++
		}
	}
	statusKey := "official_status:" + source + ":" + a.ID
	state := Status{At: ts, OK: msg == "", Message: msg}
	if !state.OK {
		var raw string
		err = tx.QueryRow("SELECT value FROM meta WHERE key=?", statusKey).Scan(&raw)
		if err != nil && err != sql.ErrNoRows {
			return result, err
		}
		var prior Status
		state.Since = ts
		if json.Unmarshal([]byte(raw), &prior) == nil && !prior.OK {
			if prior.Since > 0 {
				state.Since = prior.Since
			} else if prior.At > 0 {
				state.Since = prior.At
			}
		}
	}
	status, _ := json.Marshal(state)
	for k, v := range map[string]string{key: strconv.FormatInt(ts, 10), statusKey: string(status)} {
		if _, err = tx.Exec(`INSERT INTO meta VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, v); err != nil {
			return result, err
		}
	}
	return result, tx.Commit()
}
func (c Client) fetch(source string, a config.Account, now time.Time) ([]store.Limit, string) {
	path := filepath.Join(a.Home, "auth.json")
	url := codexURL
	if source == "claude" {
		path = filepath.Join(a.Home, ".credentials.json")
		url = claudeURL
		if c.ClaudeURL != "" {
			url = c.ClaudeURL
		}
	} else if c.CodexURL != "" {
		url = c.CodexURL
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, "확인 불가: 로그인 파일 없음"
	}
	if err != nil {
		return nil, "확인 불가: 로그인 파일 읽기 실패"
	}
	var auth struct {
		Tokens struct {
			Access  string `json:"access_token"`
			Account string `json:"account_id"`
		} `json:"tokens"`
		OAuth struct {
			Access  string `json:"accessToken"`
			Expires int64  `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(b, &auth) != nil {
		return nil, "확인 불가: 로그인 파일 해석 실패"
	}
	token := auth.Tokens.Access
	if source == "claude" {
		token = auth.OAuth.Access
		if auth.OAuth.Expires > 0 && now.UnixMilli() >= auth.OAuth.Expires {
			return nil, "로그인 만료(CLI를 쓰면 갱신돼요)"
		}
	} else if expiredJWT(token, now) {
		return nil, "로그인 만료(CLI를 쓰면 갱신돼요)"
	}
	if token == "" {
		return nil, "확인 불가: 로그인 정보 없음"
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, "확인 불가: 요청 생성 실패"
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "tokennori")
	req.Header.Set("Accept", "application/json")
	if source == "codex" && auth.Tokens.Account != "" {
		req.Header.Set("ChatGPT-Account-Id", auth.Tokens.Account)
	}
	if source == "claude" {
		req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "확인 불가: 네트워크 오류"
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 {
		return nil, "로그인 만료 · CLI에서 다시 로그인하세요"
	}
	if resp.StatusCode == 403 {
		return nil, "조회 권한 없음 · CLI에서 계정 권한을 확인하세요"
	}
	if resp.StatusCode == 429 {
		return nil, "조회 제한(잠시 뒤 다시)"
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Sprintf("확인 불가: HTTP %d", resp.StatusCode)
	}
	b, err = io.ReadAll(io.LimitReader(resp.Body, 1024*1024+1))
	if err != nil || len(b) > 1024*1024 {
		return nil, "확인 불가: 응답 읽기 실패"
	}
	var limits []store.Limit
	makeLimit := func(id, window string, mins int64, used float64, reset int64, plan string) {
		limits = append(limits, store.Limit{Source: source, Account: a.ID, ID: id, Window: window, Minutes: mins, Used: used, ResetsAt: reset, Plan: plan, ObservedAt: now.Unix()})
	}
	if source == "codex" {
		type window struct {
			Used    *float64 `json:"used_percent"`
			Seconds int64    `json:"limit_window_seconds"`
			Reset   int64    `json:"reset_at"`
		}
		type rate struct {
			Primary   *window `json:"primary_window"`
			Secondary *window `json:"secondary_window"`
		}
		var v struct {
			Plan   string `json:"plan_type"`
			Rate   *rate  `json:"rate_limit"`
			Review *rate  `json:"code_review_rate_limit"`
		}
		if json.Unmarshal(b, &v) != nil {
			return nil, "확인 불가: 응답 해석 실패"
		}
		for _, x := range []struct {
			id string
			r  *rate
		}{{"codex", v.Rate}, {"code_review", v.Review}} {
			if x.r != nil {
				for _, w := range []struct {
					name string
					v    *window
				}{{"primary", x.r.Primary}, {"secondary", x.r.Secondary}} {
					if w.v != nil && w.v.Used != nil && w.v.Seconds > 0 && w.v.Reset > 0 && *w.v.Used >= 0 && *w.v.Used <= 100 {
						makeLimit(x.id, w.name, w.v.Seconds/60, *w.v.Used, w.v.Reset, v.Plan)
					}
				}
			}
		}
	} else {
		var v map[string]json.RawMessage
		if json.Unmarshal(b, &v) != nil || v == nil {
			return nil, "확인 불가: 응답 해석 실패"
		}
		for key, raw := range v {
			id, win, mins := "claude", key, int64(10080)
			if key == "five_hour" {
				mins = 300
			} else if key == "seven_day" {
			} else if strings.HasPrefix(key, "seven_day_") && len(key) > len("seven_day_") {
				id = strings.TrimPrefix(key, "seven_day_")
				win = "seven_day"
			} else {
				continue
			}
			var w struct {
				Used  *float64 `json:"utilization"`
				Reset *string  `json:"resets_at"`
			}
			if json.Unmarshal(raw, &w) != nil || w.Used == nil || w.Reset == nil || *w.Used < 0 || *w.Used > 100 {
				continue
			}
			t, e := time.Parse(time.RFC3339Nano, *w.Reset)
			if e == nil {
				makeLimit(id, win, mins, *w.Used, t.Unix(), "")
			}
		}
	}
	if len(limits) == 0 {
		return nil, "확인 불가: 응답에 한도 없음"
	}
	return limits, ""
}
func expiredJWT(token string, now time.Time) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	b, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return false
	}
	var p struct {
		Exp int64 `json:"exp"`
	}
	return json.Unmarshal(b, &p) == nil && p.Exp > 0 && now.Unix() >= p.Exp
}
