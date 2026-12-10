// 패키지 web은 수집 결과를 정적 화면으로 만든다.
package web

import (
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/store"
)

//go:embed index.html
var page []byte

// assets는 홈 화면 설치(PWA)용 파일이다: manifest.json, sw.js, 아이콘.
//
//go:embed assets
var assets embed.FS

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
type Estimate struct {
	USD     float64 `json:"usd"`
	Known   int     `json:"known"`
	Unknown int     `json:"unknown"`
}

// 저장된 새 입력은 캐시와 분리되어 있고 출력은 추론을 포함한다.
func estimate(rows []Row, prices map[string]config.Price) Estimate {
	var e Estimate
	for _, r := range rows {
		p := prices[r.Model]
		for _, part := range []struct {
			tokens int64
			rate   *float64
		}{{r.Input, p.Input}, {r.CachedInput, p.CachedInput}, {r.CacheWrite, p.CacheWrite}, {r.Output, p.Output}} {
			if part.tokens == 0 {
				continue
			}
			if part.rate == nil || part.tokens < 0 {
				e.Unknown++
				continue
			}
			cost := float64(part.tokens) / 1e6 * *part.rate
			if math.IsInf(e.USD+cost, 0) {
				e.Unknown++
				continue
			}
			e.USD += cost
			e.Known++
		}
	}
	return e
}

type Usage struct {
	SourceCounts map[string]Counts `json:"-"`
	Estimate     Estimate          `json:"estimate"`
	Total        Counts            `json:"total"`
	Rows         []Row             `json:"rows"`
	Buckets      []Bucket          `json:"buckets"`
	// Previous는 바로 앞 같은 길이 기간의 합계다. 오늘이면 어제 같은 시각까지다.
	Previous Counts `json:"previous"`
	// Hours는 설정 시간대 기준 0~23시별 출력 토큰이다.
	Hours []int64 `json:"hours"`
	// Projects는 프로젝트(작업 폴더 이름)별 출력 토큰, PrevProjects는 앞 기간 값이다.
	Projects     map[string]int64 `json:"projects"`
	PrevProjects map[string]int64 `json:"prev_projects"`
}

// Bucket은 그래프 한 칸이다. 오늘은 한 시간, 7일·30일은 하루씩 도구별 출력 토큰을 모은다.
type Bucket struct {
	Start int64            `json:"start"`
	Tools map[string]int64 `json:"tools"`
}
type Limit struct {
	Closed   []store.EndObservation `json:"closed,omitempty"`
	Source   string                 `json:"source"`
	Kind     string                 `json:"kind"`
	LimitID  string                 `json:"limit_id"`
	Minutes  int64                  `json:"window_minutes"`
	Used     float64                `json:"used_percent"`
	Resets   int64                  `json:"resets_at"`
	Observed int64                  `json:"observed_at"`
	Plan     string                 `json:"plan"`
	// Elapsed는 값을 받은 순간까지 지난 기간 비율(%)이다. 보통 속도면 사용률도 이만큼이다.
	Elapsed   float64  `json:"elapsed_percent"`
	Projected *float64 `json:"projected_percent"`
	Pace      string   `json:"pace"`
	// History는 이번 기간의 [지난 기간 %, 사용 %] 점이다(5분 기록, 최대 historyPoints개).
	// PrevHistory는 바로 앞 기간이다. 기록이 없으면 빈 배열이다.
	History     [][2]float64 `json:"history"`
	PrevHistory [][2]float64 `json:"prev_history"`
	// Leftover는 이 속도면 초기화 때 남을 %다(예측이 없으면 지금 기준).
	Leftover *float64 `json:"leftover_percent"`
	// DailyBudget은 하루 이상 한도에서 남은 %를 남은 날에 나눈 하루 권장량이다.
	DailyBudget *float64 `json:"daily_budget"`
	// TodayUsed는 오늘(자정부터) 쓴 %다. 자정 무렵 기록이 없으면 nil이다.
	TodayUsed *float64 `json:"today_used"`
	// Expiring은 곧 초기화되는데 많이 남아 버려질 한도다.
	Expiring    bool `json:"expiring"`
	unconfirmed bool
	window      string
	account     string
}

// Key는 한도의 고유 이름(출처·계정·한도·기간)이다. 알림 기록에 쓴다.
func (l Limit) Key() string { return l.Source + "|" + l.account + "|" + l.LimitID + "|" + l.window }

// historyPoints는 기간 하나를 나누는 칸 수다. 칸마다 마지막 값만 남겨 data.json을 작게 둔다.
const historyPoints = 120

// series는 기간 시작부터의 관측을 [지난 기간 %, 사용 %] 점으로 줄인다. obs는 관측 시각 순이다.
func series(obs [][2]float64, start, window int64) [][2]float64 {
	out := [][2]float64{}
	last := -1
	for _, o := range obs {
		f := math.Min(1, math.Max(0, (o[0]-float64(start))/float64(window)))
		bin := int(math.Min(historyPoints-1, math.Floor(f*historyPoints)))
		p := [2]float64{math.Round(f*1000) / 10, math.Round(o[1]*10) / 10}
		if bin == last {
			out[len(out)-1] = p
		} else {
			out = append(out, p)
			last = bin
		}
	}
	return out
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
type LookupFailure struct {
	Account string `json:"account"`
	Source  string `json:"source"`
	Message string `json:"message"`
	Key     string `json:"-"`
	Since   int64  `json:"-"`
	At      int64  `json:"-"`
}

func (l Limit) PushLimit(account string) push.Limit {
	return push.Limit{Key: l.Key(), Account: account, Kind: l.Kind, Minutes: l.Minutes, Used: l.Used, Projected: l.Projected, Pace: l.Pace, Resets: l.Resets, Observed: l.Observed, Expiring: l.Expiring, Leftover: l.Leftover}
}

func urgentDeadlines(accounts []*Account, now int64) []int64 {
	out := []int64{}
	for _, a := range accounts {
		for _, l := range a.Limits {
			if !l.unconfirmed {
				if until := push.DangerUntil(l.PushLimit(a.Name), now); until > now {
					out = append(out, until)
				}
			}
		}
	}
	return out
}

type Data struct {
	UrgentUntil []int64         `json:"urgent_until"`
	Failures    []LookupFailure `json:"lookup_failures,omitempty"`
	GeneratedAt int64           `json:"generated_at"`
	Timezone    string          `json:"timezone"`
	LastCollect *int64          `json:"last_collect"`
	Periods     []Period        `json:"periods"`
	Accounts    []*Account      `json:"accounts"`
	// Advice는 도구마다 지금 쓰기 좋은 계정이다.
	Advice []Advice `json:"advice"`
	// PushKey는 알림을 켰을 때만 있는 공개 키다. 화면은 이 값이 있을 때만 '알림 켜기'를 보여 준다.
	PushKey string `json:"push_key,omitempty"`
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

// pace는 값을 받은 순간까지 지난 기간 비율로 초기화 때 사용률을 어림한다.
// 기간이 10% 미만 지났으면 과장되기 쉬워 예측하지 않고 현재 %만 본다.
func pace(used float64, minutes, resets, observed, now int64) (float64, *float64, string) {
	if resets <= now {
		return 0, nil, "reset"
	}
	var elapsed float64
	var projected *float64
	if window := minutes * 60; window > 0 {
		f := math.Min(1, math.Max(0, float64(observed-(resets-window))/float64(window)))
		elapsed = math.Round(f*1000) / 10
		if f >= 0.1 {
			p := math.Min(999, math.Round(used/f))
			projected = &p
		}
	}
	switch {
	case used >= 90 || projected != nil && *projected >= 100:
		return elapsed, projected, "danger"
	case used >= 70 || projected != nil && *projected >= 85:
		return elapsed, projected, "fast"
	}
	return elapsed, projected, "ok"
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
	return build(db, c, now, false)
}

func build(db *sql.DB, c config.Config, now time.Time, cloud bool) (Data, error) {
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
	d := Data{GeneratedAt: now.Unix(), Timezone: zone, PushKey: c.PushKey, Periods: []Period{{"today", "오늘", today.Unix()}, {"7d", "최근 7일", today.AddDate(0, 0, -6).Unix()}, {"30d", "최근 30일", today.AddDate(0, 0, -29).Unix()}}, Accounts: []*Account{}}
	// 칸 경계는 달력 시각으로 만들어 서머타임이 있는 시간대에서도 날짜가 밀리지 않게 한다.
	starts := map[string][]int64{}
	// 앞 기간은 달력 날짜만큼 통째로 당겨 길이를 맞춘다.
	prev := map[string][2]int64{}
	for _, p := range []struct {
		id    string
		days  int
		start time.Time
	}{{"today", 1, today}, {"7d", 7, today.AddDate(0, 0, -6)}, {"30d", 30, today.AddDate(0, 0, -29)}} {
		prev[p.id] = [2]int64{p.start.AddDate(0, 0, -p.days).Unix(), now.AddDate(0, 0, -p.days).Unix()}
	}
	for h := 0; h < 24; h++ {
		starts["today"] = append(starts["today"], time.Date(now.Year(), now.Month(), now.Day(), h, 0, 0, 0, loc).Unix())
	}
	for _, p := range []struct {
		id   string
		days int
	}{{"7d", 7}, {"30d", 30}} {
		for k := p.days - 1; k >= 0; k-- {
			starts[p.id] = append(starts[p.id], today.AddDate(0, 0, -k).Unix())
		}
	}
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
		if cloud {
			tool = cloudTool(source)
		}
		a := accounts[name]
		if a == nil {
			a = &Account{Name: name, Limits: []Limit{}, Usage: map[string]*Usage{}, sources: map[string]bool{}}
			for _, p := range d.Periods {
				u := &Usage{Rows: []Row{}, Buckets: []Bucket{}, Hours: make([]int64, 24), Projects: map[string]int64{}, PrevProjects: map[string]int64{}}
				for _, start := range starts[p.ID] {
					u.Buckets = append(u.Buckets, Bucket{start, map[string]int64{}})
				}
				a.Usage[p.ID] = u
			}
			accounts[name] = a
		}
		a.sources[source] = true
		return a, tool
	}
	rows, err := tx.Query(`SELECT source,account,limit_id,window,window_minutes,used_percent,resets_at,observed_at,plan_type FROM limits ORDER BY source,account,limit_id,window_minutes`)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var source, id string
		var l Limit
		var mins int64
		if err = rows.Scan(&source, &id, &l.LimitID, &l.window, &mins, &l.Used, &l.Resets, &l.Observed, &l.Plan); err != nil {
			rows.Close()
			return d, err
		}
		if c.Hidden(source, id) {
			continue
		}
		l.Source = source
		l.account = id
		l.Kind = kind(mins)
		l.Minutes = mins
		l.Elapsed, l.Projected, l.Pace = pace(l.Used, mins, l.Resets, l.Observed, now.Unix())
		plan(&l, now.Unix())
		l.History, l.PrevHistory = [][2]float64{}, [][2]float64{}
		a, _ := get(source, id)
		a.Limits = append(a.Limits, l)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return d, err
	}
	var hasPeriods bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='official_periods')`).Scan(&hasPeriods); err != nil {
		return d, err
	}
	// 한도 기록: 이번 기간과 바로 앞 기간을 같은 눈금(기간 진행 %)으로 맞춘다.
	for _, a := range accounts {
		for i := range a.Limits {
			l := &a.Limits[i]
			if hasPeriods {
				l.Closed, err = store.ClosedPeriods(tx, store.Limit{Source: l.Source, Account: l.account, ID: l.LimitID, Window: l.window}, now.Unix())
				if err != nil {
					return d, err
				}
			}
			w := l.Minutes * 60
			if w <= 0 {
				continue
			}
			start := l.Resets - w
			var cur, prv [][2]float64
			rows, err = tx.Query(`SELECT observed_at,used_percent FROM limit_history WHERE source=? AND account=? AND limit_id=? AND window=? AND observed_at>=? AND observed_at<? AND observed_at<=? ORDER BY observed_at`, l.Source, l.account, l.LimitID, l.window, start-w, l.Resets, now.Unix())
			if err != nil {
				return d, err
			}
			for rows.Next() {
				var t int64
				var used float64
				if err = rows.Scan(&t, &used); err != nil {
					rows.Close()
					return d, err
				}
				if t >= start {
					cur = append(cur, [2]float64{float64(t), used})
				} else {
					prv = append(prv, [2]float64{float64(t), used})
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return d, err
			}
			l.History, l.PrevHistory = series(cur, start, w), series(prv, start-w, w)
			// 오늘 쓴 %: 기간이 오늘 시작했으면 0부터, 아니면 자정 앞 3시간 안의 마지막 기록부터.
			// 그보다 오래된 기록이면 사이에 쓴 양이 섞이므로 모른다고 둔다.
			if l.Minutes >= 1440 && l.Pace != "reset" {
				base, ok := 0.0, start >= today.Unix()
				for _, o := range cur {
					if int64(o[0]) > today.Unix() {
						break
					}
					base, ok = o[1], today.Unix()-int64(o[0]) <= todayBaseGap
				}
				if ok {
					v := round1(math.Max(0, l.Used-base))
					l.TodayUsed = &v
				}
			}
		}
	}
	// 예전 DB(수집 전 web 명령)는 cwd 열이 없을 수 있다.
	cwdCol := `''`
	var hasCwd int
	if err = tx.QueryRow(`SELECT count(*) FROM pragma_table_info('usage') WHERE name='cwd'`).Scan(&hasCwd); err != nil {
		return d, err
	}
	if hasCwd > 0 {
		cwdCol = `cwd`
	}
	projectOf := map[string]string{} // 같은 폴더는 이름을 한 번만 계산한다
	// 기간 밖의 계정도 보여 주되 미래 사용량은 합산하지 않는다.
	rows, err = tx.Query(`SELECT source,account,model,ts,input,cached_input,cache_write,output,reasoning,` + cwdCol + ` FROM usage ORDER BY source,account,model`)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var source, id, model, cwd string
		var ts int64
		var n Counts
		if err = rows.Scan(&source, &id, &model, &ts, &n.Input, &n.CachedInput, &n.CacheWrite, &n.Output, &n.Reasoning, &cwd); err != nil {
			rows.Close()
			return d, err
		}
		if c.Hidden(source, id) {
			continue
		}
		n.Count = 1
		a, tool := get(source, id)
		hour := time.Unix(ts, 0).In(loc).Hour()
		project, ok := projectOf[cwd]
		if !ok {
			project = c.Project(cwd)
			projectOf[cwd] = project
		}
		for _, p := range d.Periods {
			u := a.Usage[p.ID]
			if w := prev[p.ID]; ts >= w[0] && ts <= w[1] {
				add(&u.Previous, n)
				if n.Output > 0 {
					u.PrevProjects[project] += n.Output
				}
			}
			if ts < p.Start || ts > now.Unix() {
				continue
			}
			add(&u.Total, n)
			if !cloud {
				if u.SourceCounts == nil {
					u.SourceCounts = make(map[string]Counts)
				}
				counts := u.SourceCounts[source]
				add(&counts, n)
				u.SourceCounts[source] = counts
			}
			u.Hours[hour] += n.Output
			if n.Output > 0 {
				u.Projects[project] += n.Output
			}
			if i := sort.Search(len(u.Buckets), func(i int) bool { return u.Buckets[i].Start > ts }) - 1; i >= 0 {
				u.Buckets[i].Tools[tool] += n.Output
			}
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
	checked := map[string]bool{}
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
		if len(parts) != 3 || c.Hidden(parts[1], parts[2]) {
			continue
		}
		checked[key] = true
		var status struct {
			At      int64  `json:"at"`
			Since   int64  `json:"since"`
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(value), &status) == nil && c.LimitsEnabled() && !status.OK && status.Message != "" {
			a, _ := get(parts[1], parts[2])
			if status.Since == 0 {
				status.Since = status.At
			}
			d.Failures = append(d.Failures, LookupFailure{a.Name, parts[1], status.Message, key, status.Since, status.At})
			for i := range a.Limits {
				l := &a.Limits[i]
				if l.Source == parts[1] && l.account == parts[2] {
					l.unconfirmed = true
				}
			}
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
	if c.LimitsEnabled() {
		for _, group := range []struct {
			source   string
			accounts []config.Account
		}{{"codex", c.Codex}, {"claude", c.Claude}} {
			for _, acct := range group.accounts {
				key := "official_status:" + group.source + ":" + acct.ID
				if !checked[key] {
					name, _ := c.Label(group.source, acct.ID)
					d.Failures = append(d.Failures, LookupFailure{Account: name, Source: group.source, Message: "첫 공식 조회 대기"})
				}
			}
		}
	}

	for _, a := range accounts {
		if len(a.Limits) == 0 && a.sources["claude"] && !c.LimitsEnabled() { // Hermes가 같은 Claude 계정을 써도 안내한다
			a.LimitsNote = "Claude 한도는 공식 조회를 켜면 보여요"
		}
		for _, u := range a.Usage {
			u.Estimate = estimate(u.Rows, c.Prices)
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
	d.UrgentUntil = urgentDeadlines(d.Accounts, now.Unix())
	d.Advice = advise(d.Accounts, now.Unix())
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
	_, err := WriteData(db, c, dir, now)
	return err
}

// WriteData는 Write와 같고, 만든 화면 값을 돌려준다(알림 판단에 다시 쓴다).
func WriteData(db *sql.DB, c config.Config, dir string, now time.Time) (Data, error) {
	d, err := Build(db, c, now)
	if err != nil {
		return d, err
	}
	// 화면만 읽는 파일이라 줄바꿈 없이 쓴다(한도 기록 점이 많아 들여쓰면 크기가 몇 배가 된다).
	b, err := json.Marshal(d)
	if err != nil {
		return d, err
	}
	b = append(b, '\n')
	if err = os.MkdirAll(dir, 0755); err != nil {
		return d, err
	}
	if err = atomicWrite(filepath.Join(dir, "data.json"), b); err != nil {
		return d, err
	}
	if err = writeIfChanged(filepath.Join(dir, "index.html"), page); err != nil {
		return d, err
	}
	entries, err := assets.ReadDir("assets")
	if err != nil {
		return d, err
	}
	for _, e := range entries {
		b, err := assets.ReadFile("assets/" + e.Name())
		if err != nil {
			return d, err
		}
		if err = writeIfChanged(filepath.Join(dir, e.Name()), b); err != nil {
			return d, err
		}
	}
	return d, nil
}

// writeIfChanged는 내용이 같으면 파일을 건드리지 않는다(5분마다 수정 시각이 바뀌지 않게).
func writeIfChanged(path string, data []byte) error {
	old, err := os.ReadFile(path)
	if err == nil && string(old) == string(data) {
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return atomicWrite(path, data)
}
