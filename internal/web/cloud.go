package web

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

const MaxCloudBytes = 512 << 10
const cloudVersion = 1
const failedLookup = "공식 조회를 확인하지 못했어요"
const pendingLookup = "첫 공식 조회 대기"
const disabledLookup = "Claude 한도는 공식 조회를 켜면 보여요"

var errCloud = errors.New("클라우드 스냅샷 형식 또는 크기 오류")

// CloudData is a separate wire contract. Never marshal the local Data to the cloud.
type CloudData struct {
	Version     int             `json:"version"`
	GeneratedAt int64           `json:"generated_at"`
	Timezone    string          `json:"timezone"`
	LastCollect *int64          `json:"last_collect"`
	Periods     []Period        `json:"periods"`
	Accounts    []cloudAccount  `json:"accounts"`
	Failures    []LookupFailure `json:"lookup_failures,omitempty"`
	Advice      []Advice        `json:"advice"`
	UrgentUntil []int64         `json:"urgent_until"`
	// Named면 이름이 가명이 아니라 설정에 적은 실제 이름이다.
	Named bool `json:"named,omitempty"`
}

type cloudAccount struct {
	Name         string            `json:"name"`
	Limits       []cloudLimit      `json:"limits"`
	LimitsNote   string            `json:"limits_note"`
	LimitsStatus string            `json:"limits_status"`
	Usage        map[string]*Usage `json:"usage"`
}

type cloudLimit struct {
	Closed      []store.EndObservation `json:"closed,omitempty"`
	Source      string                 `json:"source"`
	Kind        string                 `json:"kind"`
	LimitID     string                 `json:"limit_id"`
	Minutes     int64                  `json:"window_minutes"`
	Used        float64                `json:"used_percent"`
	Resets      int64                  `json:"resets_at"`
	Observed    int64                  `json:"observed_at"`
	Elapsed     float64                `json:"elapsed_percent"`
	Projected   *float64               `json:"projected_percent"`
	Pace        string                 `json:"pace"`
	History     [][2]float64           `json:"history"`
	PrevHistory [][2]float64           `json:"prev_history"`
	Leftover    *float64               `json:"leftover_percent"`
	DailyBudget *float64               `json:"daily_budget"`
	TodayUsed   *float64               `json:"today_used"`
	Expiring    bool                   `json:"expiring"`
}

func cloudTool(source string) string {
	switch source {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude Code"
	case "hermes":
		return "Hermes"
	default:
		return "기타 도구"
	}
}

func cloudSource(s string) string {
	switch s {
	case "codex", "claude", "hermes":
		return s
	}
	return "other"
}

func pseudonym(key, domain, label string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(domain + "\x00" + label))
	return domain + " " + hex.EncodeToString(mac.Sum(nil)[:10])
}

// BuildCloud recomputes tool buckets from source IDs, then projects an allowlisted snapshot.
func BuildCloud(db *sql.DB, c config.Config, now time.Time, key string) ([]byte, error) {
	if len(key) < 32 {
		return nil, errCloud
	}
	local, err := build(db, c, now, true)
	if err != nil {
		return nil, errCloud
	}
	d := CloudData{Version: cloudVersion, GeneratedAt: local.GeneratedAt, Timezone: local.Timezone, LastCollect: local.LastCollect, Periods: local.Periods, Accounts: make([]cloudAccount, 0, len(local.Accounts)), Advice: []Advice{}, UrgentUntil: append([]int64{}, local.UrgentUntil...), Named: c.CloudRealNames}
	name := func(domain, s string) string {
		if c.CloudRealNames {
			return s
		}
		return pseudonym(key, domain, s)
	}
	account := func(s string) string { return name("계정", s) }
	projects := func(src map[string]int64) map[string]int64 {
		out := make(map[string]int64, len(src))
		for p, v := range src {
			if p != "알 수 없음" {
				p = name("프로젝트", p)
			}
			out[p] += v
		}
		return out
	}
	for _, a := range local.Accounts {
		safe := cloudAccount{Name: account(a.Name), Limits: []cloudLimit{}, Usage: make(map[string]*Usage, len(a.Usage))}
		if a.LimitsNote != "" {
			safe.LimitsNote = disabledLookup
		}
		if a.LimitsStatus != "" {
			safe.LimitsStatus = failedLookup
		}
		for id, u := range a.Usage {
			v := &Usage{Estimate: u.Estimate, Total: u.Total, Rows: make([]Row, 0, len(u.Rows)), Buckets: u.Buckets, Previous: u.Previous, Hours: u.Hours, Projects: projects(u.Projects), PrevProjects: projects(u.PrevProjects)}
			for _, r := range u.Rows {
				v.Rows = append(v.Rows, Row{Tool: r.Tool, Model: name("모델", r.Model), Counts: r.Counts})
			}
			safe.Usage[id] = v
		}
		for _, l := range a.Limits {
			id := l.LimitID
			if id != "codex" && id != "claude" {
				id = name("한도", id)
			}
			safe.Limits = append(safe.Limits, cloudLimit{Closed: l.Closed, Source: cloudSource(l.Source), Kind: kind(l.Minutes), LimitID: id, Minutes: l.Minutes, Used: l.Used, Resets: l.Resets, Observed: l.Observed, Elapsed: l.Elapsed, Projected: l.Projected, Pace: l.Pace, History: l.History, PrevHistory: l.PrevHistory, Leftover: l.Leftover, DailyBudget: l.DailyBudget, TodayUsed: l.TodayUsed, Expiring: l.Expiring})
		}
		d.Accounts = append(d.Accounts, safe)
	}
	for _, f := range local.Failures {
		msg := failedLookup
		if f.Key == "" {
			msg = pendingLookup
		}
		d.Failures = append(d.Failures, LookupFailure{Account: account(f.Account), Source: cloudSource(f.Source), Message: msg})
	}
	for _, v := range local.Advice {
		if v.State == "go" {
			v.Account = account(v.Account)
		}
		d.Advice = append(d.Advice, v)
	}
	if !d.valid() {
		return nil, errCloud
	}
	b, err := json.Marshal(d)
	if err != nil || len(b) > MaxCloudBytes {
		return nil, errCloud
	}
	return b, nil
}

// DecodeCloud rejects unknown fields and unsafe free text. Store a typed re-encoding, never the raw request.
func DecodeCloud(b []byte) (CloudData, error) {
	var d CloudData
	if len(b) > MaxCloudBytes {
		return d, errCloud
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF || !d.valid() {
		return CloudData{}, errCloud
	}
	return d, nil
}

func cloudZone(z string) bool {
	switch z {
	case "UTC", "Etc/UTC", "Asia/Seoul", "Asia/Tokyo", "Asia/Singapore", "Europe/London", "Europe/Berlin", "America/New_York", "America/Chicago", "America/Denver", "America/Los_Angeles", "Australia/Sydney":
		return true
	}
	return false
}

var cloudAlias = regexp.MustCompile(`^[a-f0-9]{20}$`)
var cloudKind = regexp.MustCompile(`^(주간|[0-9]{1,6}(일|시간|분))$`)

func alias(s, prefix string) bool {
	rest, ok := strings.CutPrefix(s, prefix+" ")
	return ok && cloudAlias.MatchString(rest)
}

// label은 가명 모드면 가명 형식만, 실명 모드면 짧은 일반 글자만 허용한다.
func (d CloudData) label(s, prefix string) bool {
	if !d.Named {
		return alias(s, prefix)
	}
	if s == "" || len(s) > 200 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '<' || r == '>' {
			return false
		}
	}
	return true
}
func allowedTool(s string) bool {
	return s == "Codex" || s == "Claude Code" || s == "Hermes" || s == "기타 도구"
}

func (d CloudData) valid() bool {
	if d.Version != cloudVersion || !cloudZone(d.Timezone) || d.GeneratedAt <= 0 || d.GeneratedAt > 253402300799 || d.LastCollect == nil || *d.LastCollect <= 0 || *d.LastCollect > d.GeneratedAt || len(d.Periods) != 3 || d.Accounts == nil || len(d.Accounts) > 64 || len(d.Failures) > 256 || len(d.Advice) > 2 || len(d.UrgentUntil) > 1024 {
		return false
	}
	periodIDs := [3]string{"today", "7d", "30d"}
	for i, p := range d.Periods {
		if p.ID != periodIDs[i] || p.Name != [3]string{"오늘", "최근 7일", "최근 30일"}[i] || p.Start <= 0 || p.Start > d.GeneratedAt {
			return false
		}
	}
	seen := map[string]bool{}
	for _, a := range d.Accounts {
		if !d.label(a.Name, "계정") || seen[a.Name] || a.Limits == nil || len(a.Limits) > 32 || len(a.Usage) != 3 || (a.LimitsNote != "" && a.LimitsNote != disabledLookup) || (a.LimitsStatus != "" && a.LimitsStatus != failedLookup) {
			return false
		}
		seen[a.Name] = true
		for i, id := range periodIDs {
			u := a.Usage[id]
			if u == nil || u.Rows == nil || len(u.Rows) > 512 || len(u.Hours) != 24 || len(u.Buckets) != [3]int{24, 7, 30}[i] || len(u.Projects) > 512 || len(u.PrevProjects) > 512 {
				return false
			}
			for _, r := range u.Rows {
				if !allowedTool(r.Tool) || !d.label(r.Model, "모델") {
					return false
				}
			}
			for _, b := range u.Buckets {
				if b.Tools == nil || b.Start <= 0 || b.Start > 253402300799 {
					return false
				}
				for t := range b.Tools {
					if !allowedTool(t) {
						return false
					}
				}
			}
			for _, m := range []map[string]int64{u.Projects, u.PrevProjects} {
				for p := range m {
					if p != "알 수 없음" && !d.label(p, "프로젝트") {
						return false
					}
				}
			}
		}
		for _, l := range a.Limits {
			if l.Source != cloudSource(l.Source) || l.Kind != kind(l.Minutes) || l.Minutes < 0 || l.Minutes > 525600 || (l.LimitID != "codex" && l.LimitID != "claude" && !d.label(l.LimitID, "한도")) || len(l.History) > 120 || len(l.PrevHistory) > 120 || len(l.Closed) > 16 {
				return false
			}
			switch l.Pace {
			case "ok", "fast", "danger", "reset":
			default:
				return false
			}
		}
	}
	for _, a := range d.Advice {
		if (a.Source != "codex" && a.Source != "claude") || a.Tool != cloudTool(a.Source) {
			return false
		}
		switch a.State {
		case "go":
			if !seen[a.Account] || !cloudKind.MatchString(a.Kind) || a.Left == nil {
				return false
			}
		case "wait":
			if a.Account != "" || a.Kind != "" {
				return false
			}
		default:
			return false
		}
	}
	for _, f := range d.Failures {
		if !d.label(f.Account, "계정") || f.Source != cloudSource(f.Source) || (f.Message != pendingLookup && f.Message != failedLookup) {
			return false
		}
	}
	return true
}
