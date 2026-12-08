// 패키지 web은 수집 결과를 정적 화면으로 만든다.
package web

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
)

//go:embed index.html
var page []byte

type Counts struct {
	Count       int64 `json:"count"`
	Input       int64 `json:"input"`
	CachedInput int64 `json:"cached_input"`
	CacheWrite  int64 `json:"cache_write"`
	Output      int64 `json:"output"`
	Reasoning   int64 `json:"reasoning"`
}
type Row struct {
	Tool  string `json:"tool"`
	Model string `json:"model"`
	Counts
}
type Usage struct {
	SourceCounts map[string]Counts `json:"-"`
	Total        Counts            `json:"total"`
	Rows         []Row             `json:"rows"`
}
type Limit struct {
	Minutes  int64   `json:"-"`
	Source   string  `json:"source"`
	Kind     string  `json:"kind"`
	LimitID  string  `json:"limit_id"`
	Used     float64 `json:"used_percent"`
	Resets   int64   `json:"resets_at"`
	Observed int64   `json:"observed_at"`
	Plan     string  `json:"plan"`
}
type Account struct {
	Name         string            `json:"name"`
	Limits       []Limit           `json:"limits"`
	LimitsNote   string            `json:"limits_note"`
	LimitsStatus string            `json:"limits_status"`
	Usage        map[string]*Usage `json:"usage"`
	sources      map[string]bool
}
type Period struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Start int64  `json:"start"`
}
type Data struct {
	GeneratedAt int64      `json:"generated_at"`
	Timezone    string     `json:"timezone"`
	LastCollect *int64     `json:"last_collect"`
	Periods     []Period   `json:"periods"`
	Accounts    []*Account `json:"accounts"`
}

func kind(n int64) string {
	if n == 300 {
		return "5시간"
	}
	if n == 10080 {
		return "주간"
	}
	if n%1440 == 0 {
		return fmt.Sprintf("%d일", n/1440)
	}
	if n%60 == 0 {
		return fmt.Sprintf("%d시간", n/60)
	}
	return fmt.Sprintf("%d분", n)
}
func add(a *Counts, b Counts) {
	a.Count += b.Count
	a.Input += b.Input
	a.CachedInput += b.CachedInput
	a.CacheWrite += b.CacheWrite
	a.Output += b.Output
	a.Reasoning += b.Reasoning
}

// Build는 일관된 DB 스냅샷에서 화면 값을 계산한다.
func Build(db *sql.DB, c config.Config, now time.Time) (Data, error) {
	loc := time.Local
	zone := c.Timezone
	if zone == "" {
		zone = loc.String()
		if zone == "Local" {
			if path, e := filepath.EvalSymlinks("/etc/localtime"); e == nil {
				if i := strings.Index(path, "/zoneinfo/"); i >= 0 {
					zone = path[i+len("/zoneinfo/"):]
				}
			}
		}
		if zone == "Local" || zone == "" {
			zone = "UTC"
			loc = time.UTC
		}
	}
	var err error
	if c.Timezone != "" {
		loc, err = time.LoadLocation(c.Timezone)
		if err != nil {
			return Data{}, err
		}
	}
	now = now.In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	d := Data{GeneratedAt: now.Unix(), Timezone: zone, Periods: []Period{{"today", "오늘", today.Unix()}, {"7d", "최근 7일", today.AddDate(0, 0, -6).Unix()}, {"30d", "최근 30일", today.AddDate(0, 0, -29).Unix()}}, Accounts: []*Account{}}
	tx, err := db.Begin()
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	var last sql.NullInt64
	err = tx.QueryRow(`SELECT CAST(value AS INTEGER) FROM meta WHERE key='last_collect'`).Scan(&last)
	if err != nil && err != sql.ErrNoRows {
		return d, err
	}
	if last.Valid {
		d.LastCollect = &last.Int64
	}
	accounts := map[string]*Account{}
	get := func(source, id string) (*Account, string) {
		name, tool := c.Label(source, id)
		a := accounts[name]
		if a == nil {
			a = &Account{Name: name, Limits: []Limit{}, Usage: map[string]*Usage{}, sources: map[string]bool{}}
			for _, p := range d.Periods {
				a.Usage[p.ID] = &Usage{Rows: []Row{}, SourceCounts: map[string]Counts{}}
			}
			accounts[name] = a
		}
		a.sources[source] = true
		return a, tool
	}
	rows, err := tx.Query(`SELECT source,account,limit_id,window_minutes,used_percent,resets_at,observed_at,plan_type FROM limits ORDER BY source,account,limit_id,window_minutes`)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var source, id string
		var l Limit
		var mins int64
		if err = rows.Scan(&source, &id, &l.LimitID, &mins, &l.Used, &l.Resets, &l.Observed, &l.Plan); err != nil {
			rows.Close()
			return d, err
		}
		l.Source = source
		l.Minutes = mins
		l.Kind = kind(mins)
		a, _ := get(source, id)
		a.Limits = append(a.Limits, l)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return d, err
	}
	// 기간 밖의 계정도 보여 주되 미래 사용량은 합산하지 않는다.
	rows, err = tx.Query(`SELECT source,account,model,ts,input,cached_input,cache_write,output,reasoning FROM usage ORDER BY source,account,model`)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var source, id, model string
		var ts int64
		var n Counts
		if err = rows.Scan(&source, &id, &model, &ts, &n.Input, &n.CachedInput, &n.CacheWrite, &n.Output, &n.Reasoning); err != nil {
			rows.Close()
			return d, err
		}
		n.Count = 1
		a, tool := get(source, id)
		for _, p := range d.Periods {
			if ts < p.Start || ts > now.Unix() {
				continue
			}
			u := a.Usage[p.ID]
			add(&u.Total, n)
			bySource := u.SourceCounts[source]
			add(&bySource, n)
			u.SourceCounts[source] = bySource
			found := false
			for i := range u.Rows {
				if u.Rows[i].Tool == tool && u.Rows[i].Model == model {
					add(&u.Rows[i].Counts, n)
					found = true
					break
				}
			}
			if !found {
				u.Rows = append(u.Rows, Row{tool, model, n})
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return d, err
	}
	rows, err = tx.Query(`SELECT key,value FROM meta WHERE key LIKE 'official_status:%' ORDER BY key`)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var key, value string
		if err = rows.Scan(&key, &value); err != nil {
			rows.Close()
			return d, err
		}
		parts := strings.SplitN(key, ":", 3)
		if len(parts) != 3 {
			continue
		}
		var status struct {
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(value), &status) == nil && !status.OK && status.Message != "" {
			a, _ := get(parts[1], parts[2])
			if a.LimitsStatus == "" {
				a.LimitsStatus = status.Message
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return d, err
	}
	for _, a := range accounts {
		if len(a.Limits) == 0 && a.sources["claude"] && !c.LimitsEnabled() { // Hermes가 같은 Claude 계정을 써도 안내한다
			a.LimitsNote = "Claude 한도는 공식 조회를 켜면 보여요"
		}
		for _, u := range a.Usage {
			sort.Slice(u.Rows, func(i, j int) bool {
				if u.Rows[i].Output != u.Rows[j].Output {
					return u.Rows[i].Output > u.Rows[j].Output
				}
				if u.Rows[i].Tool != u.Rows[j].Tool {
					return u.Rows[i].Tool < u.Rows[j].Tool
				}
				return u.Rows[i].Model < u.Rows[j].Model
			})
		}
		d.Accounts = append(d.Accounts, a)
	}
	sort.Slice(d.Accounts, func(i, j int) bool {
		a, b := d.Accounts[i], d.Accounts[j]
		if (len(a.Limits) > 0) != (len(b.Limits) > 0) {
			return len(a.Limits) > 0
		}
		if a.Usage["30d"].Total.Output != b.Usage["30d"].Total.Output {
			return a.Usage["30d"].Total.Output > b.Usage["30d"].Total.Output
		}
		return a.Name < b.Name
	})
	return d, tx.Commit()
}
func atomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tokennori-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0644); err == nil {
		_, err = f.Write(data)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Write는 임시 파일을 완성한 다음 교체한다.
func Write(db *sql.DB, c config.Config, dir string, now time.Time) error {
	d, err := Build(db, c, now)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if err = atomicWrite(filepath.Join(dir, "data.json"), b); err != nil {
		return err
	}
	p := filepath.Join(dir, "index.html")
	old, err := os.ReadFile(p)
	if err == nil && string(old) == string(page) {
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return atomicWrite(p, page)
}
