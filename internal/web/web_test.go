package web

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

func TestBuildAndWrite(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	c := config.Config{Timezone: "Asia/Seoul", Codex: []config.Account{{ID: "c", Name: "계정 A"}}, Hermes: []config.Account{{ID: "h", Name: "Hermes", Providers: map[string]string{"openai": "계정 A"}}}}
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.Usage{{Source: "codex", Account: "c", Key: "1", Model: "model-a", TS: now.Unix(), Output: 10, Input: 3}, {Source: "hermes", Account: "h:openai", Key: "2", Model: "model-b", TS: now.Add(-24 * time.Hour).Unix(), Output: 20}, {Source: "hermes", Account: "h:anthropic", Key: "3", Model: "model-c", TS: now.AddDate(0, 0, -7).Unix(), Output: 30}, {Source: "claude", Account: "other", Key: "4", Model: "model-d", TS: now.AddDate(0, 0, -30).Unix(), Output: 100}} {
		if _, err = store.PutUsage(tx, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.PutLimit(tx, store.Limit{Source: "codex", Account: "c", ID: "codex", Window: "week", Minutes: 10080, Used: 11, ResetsAt: now.Unix() + 100, ObservedAt: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	d, err := Build(s.DB, c, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Accounts) != 3 || d.Accounts[0].Name != "계정 A" || d.Accounts[1].Name != "Hermes · anthropic" {
		t.Fatalf("계정 순서: %+v", d.Accounts)
	}
	a := d.Accounts[0]
	if b := a.Usage["7d"].Buckets; len(b) != 7 || b[6].Tools["Codex"] != 10 || b[5].Tools["Hermes"] != 20 || len(b[0].Tools) != 0 {
		t.Fatalf("7일 칸: %+v", b)
	}
	if b := a.Usage["today"].Buckets; len(b) != 24 || b[21].Tools["Codex"] != 10 || b[0].Start != d.Periods[0].Start || b[1].Start-b[0].Start != 3600 {
		t.Fatalf("오늘 칸: %+v", b)
	}
	if b := a.Usage["30d"].Buckets; len(b) != 30 || b[29].Start != d.Periods[0].Start {
		t.Fatalf("30일 칸: %d", len(b))
	}
	if a.Usage["today"].Previous.Output != 20 || a.Usage["7d"].Previous.Output != 0 || d.Accounts[1].Usage["7d"].Previous.Output != 30 {
		t.Fatalf("앞 기간: %+v %+v", a.Usage["today"].Previous, d.Accounts[1].Usage["7d"].Previous)
	}
	if h := a.Usage["7d"].Hours; len(h) != 24 || h[21] != 30 || h[0] != 0 {
		t.Fatalf("시간대: %v", h)
	}
	if l := a.Limits[0]; l.Minutes != 10080 || l.Pace != "ok" || l.Projected == nil || *l.Projected != 11 {
		t.Fatalf("한도 속도: %+v", l)
	}
	if a.Usage["today"].Total.Output != 10 || a.Usage["7d"].Total.Output != 30 || a.Usage["7d"].Rows[0].Tool != "Hermes" || d.Accounts[1].Usage["7d"].Total.Output != 0 || d.Accounts[1].Usage["30d"].Total.Output != 30 {
		t.Fatalf("기간 합계: %+v", d.Accounts)
	}
	target := filepath.Join(dir, "web")
	if err = Write(s.DB, c, target, now); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(target, "index.html")
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err = os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	if err = Write(s.DB, c, target, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(p)
	if err != nil || !info.ModTime().Equal(old) {
		t.Fatal("동일한 화면을 다시 씀", err)
	}
	for _, name := range []string{"index.html", "data.json"} {
		info, err = os.Stat(filepath.Join(target, name))
		if err != nil || info.Mode().Perm() != 0644 {
			t.Fatal(name, info, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(target, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded Data
	if err = json.Unmarshal(b, &decoded); err != nil || decoded.GeneratedAt != now.Add(time.Minute).Unix() {
		t.Fatal(err)
	}
}
func TestInstallFiles(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	target := t.TempDir()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	if err = Write(s.DB, config.Config{}, target, now); err != nil {
		t.Fatal(err)
	}
	// 홈 화면 설치에 필요한 파일이 모두 쓰이고 공개 권한이다.
	for _, name := range []string{"manifest.json", "sw.js", "icon-192.png", "icon-512.png", "apple-touch-icon.png", "badge-96.png"} {
		info, err := os.Stat(filepath.Join(target, name))
		if err != nil || info.Mode().Perm() != 0644 || info.Size() == 0 {
			t.Fatal(name, info, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(target, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Name, StartURL, Display string
		Icons                   []struct{ Src, Sizes, Purpose string }
	}
	if err = json.Unmarshal(b, &m); err != nil || m.Name != "Tokennori" || m.Display != "standalone" || len(m.Icons) < 2 {
		t.Fatalf("manifest: %+v %v", m, err)
	}
	sizes := map[string]bool{}
	for _, i := range m.Icons {
		if _, err = os.Stat(filepath.Join(target, i.Src)); err != nil {
			t.Fatal("아이콘 없음:", i.Src)
		}
		sizes[i.Sizes] = true
	}
	if !sizes["192x192"] || !sizes["512x512"] {
		t.Fatalf("설치에 필요한 아이콘 크기: %v", sizes)
	}
	page, err := os.ReadFile(filepath.Join(target, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`rel="manifest" href="manifest.json"`, `rel="apple-touch-icon"`, `serviceWorker.register('sw.js')`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("index.html에 %q 없음", want)
		}
	}
	// 같은 내용이면 다시 쓰지 않는다.
	p := filepath.Join(target, "sw.js")
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err = os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	if err = Write(s.DB, config.Config{}, target, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(p); err != nil || !info.ModTime().Equal(old) {
		t.Fatal("같은 파일을 다시 씀", err)
	}
}

func TestDemo(t *testing.T) {
	b, err := os.ReadFile("../../testdata/web/data.json")
	if err != nil {
		t.Fatal(err)
	}
	var d Data
	if err = json.Unmarshal(b, &d); err != nil || len(d.Accounts) < 2 || len(d.Periods) != 3 {
		t.Fatal("데모 형식", err)
	}
}

func TestPace(t *testing.T) {
	const day, week = int64(86400), int64(10080)
	now := int64(1_000_000_000)
	reset := now + 3*day // 주간 기간의 4/7이 지남
	for _, tc := range []struct {
		name     string
		used     float64
		minutes  int64
		resets   int64
		observed int64
		elapsed  float64
		proj     float64 // -1이면 예측 없음
		state    string
	}{
		{"보통 속도 여유", 40, week, reset, now, 57.1, 70, "ok"},
		{"빠름 예상 85% 이상", 50, week, reset, now, 57.1, 88, "fast"},
		{"한도 초과 예상", 60, week, reset, now, 57.1, 105, "danger"},
		{"70% 이상에 초과 예상이면 위험", 72, week, reset, now, 57.1, 126, "danger"},
		{"초기화 직전 높은 %는 예측대로", 75, week, now + 600, now, 99.9, 75, "fast"},
		{"90% 이상은 위험", 91, week, now + 600, now, 99.9, 91, "danger"},
		{"기간 초반은 예측 안 함", 8, 300, now + 290*60, now, 3.3, -1, "ok"},
		{"초반이라도 높은 %는 빠름", 75, 300, now + 290*60, now, 3.3, -1, "fast"},
		{"관측 시점 기준으로 계산", 40, week, reset, now - day, 42.9, 93, "fast"},
		{"초기화 지남", 99, week, now - 1, now - 100, 0, -1, "reset"},
	} {
		elapsed, proj, state := pace(tc.used, tc.minutes, tc.resets, tc.observed, now)
		got := -1.0
		if proj != nil {
			got = *proj
		}
		if elapsed != tc.elapsed || got != tc.proj || state != tc.state {
			t.Errorf("%s: 지남 %v 예상 %v 상태 %s", tc.name, elapsed, got, state)
		}
	}
}

func TestLimitHistory(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC).Unix()
	const w = int64(300 * 60)
	reset := now + w/2 // 5시간 기간의 절반이 지남
	start := reset - w
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	put := func(id string, minutes, resets, observed int64, used float64) {
		if _, err = store.PutLimit(tx, store.Limit{Source: "claude", Account: "a", ID: id, Window: "five_hour", Minutes: minutes, Used: used, ResetsAt: resets, ObservedAt: observed}); err != nil {
			t.Fatal(err)
		}
	}
	// 지난 기간(25%·50% 지점), 이번 기간(10%·40%·지금), 더 오래된 기록(무시)
	put("claude", 300, start-w, start-2*w+w/2, 1)
	put("claude", 300, start, start-w+w/4, 10)
	put("claude", 300, start, start-w+w/2, 30)
	put("claude", 300, reset, start+w/10, 5)
	put("claude", 300, reset, start+w*4/10, 20)
	put("claude", 300, reset, now, 33)
	// 주간 한도: 기록이 많아도 120점 이하로 줄이고 마지막 값은 남긴다
	const week = int64(10080 * 60)
	for k := int64(0); k < 1000; k++ {
		put("weekly", 10080, now+week/2, now-week/2+k*(week/2)/1000, float64(k)/10)
	}
	put("weekly", 10080, now+week/2, now, 100)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	d, err := Build(s.DB, config.Config{}, time.Unix(now, 0))
	if err != nil {
		t.Fatal(err)
	}
	var five, weekly Limit
	for _, l := range d.Accounts[0].Limits {
		if l.LimitID == "claude" {
			five = l
		} else {
			weekly = l
		}
	}
	want := [][2]float64{{10, 5}, {40, 20}, {50, 33}}
	if len(five.History) != 3 || five.History[0] != want[0] || five.History[1] != want[1] || five.History[2] != want[2] {
		t.Fatalf("이번 기간: %v", five.History)
	}
	if len(five.PrevHistory) != 2 || five.PrevHistory[0] != [2]float64{25, 10} || five.PrevHistory[1] != [2]float64{50, 30} {
		t.Fatalf("지난 기간: %v", five.PrevHistory)
	}
	if n := len(weekly.History); n > 120 || n < 50 || weekly.History[n-1] != [2]float64{50, 100} {
		t.Fatalf("주간 점 %d개, 마지막 %v", n, weekly.History[n-1])
	}
	if weekly.PrevHistory == nil || len(weekly.PrevHistory) != 0 {
		t.Fatalf("지난 기간 기록이 없으면 빈 배열: %v", weekly.PrevHistory)
	}
}

func TestProjects(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	c := config.Config{Timezone: "UTC", Home: "/home/demo", Codex: []config.Account{{ID: "c", Name: "계정 A"}}}
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i, u := range []struct {
		cwd    string
		ago    time.Duration
		output int64
	}{{"/home/demo/apps/alpha", time.Hour, 10}, {"/home/demo/apps/alpha/web", 2 * time.Hour, 5}, {"/home/demo", 3 * time.Hour, 7}, {"", 4 * time.Hour, 1}, {"/home/demo/apps/beta", 8 * 24 * time.Hour, 20}} {
		if _, err = store.PutUsage(tx, store.Usage{Source: "codex", Account: "c", Key: string(rune('a' + i)), Model: "m", TS: now.Add(-u.ago).Unix(), Output: u.output, Cwd: u.cwd}); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	d, err := Build(s.DB, c, now)
	if err != nil {
		t.Fatal(err)
	}
	u := d.Accounts[0].Usage["7d"]
	if len(u.Projects) != 3 || u.Projects["alpha"] != 15 || u.Projects["일반"] != 7 || u.Projects["알 수 없음"] != 1 {
		t.Fatalf("7일 프로젝트: %v", u.Projects)
	}
	if len(u.PrevProjects) != 1 || u.PrevProjects["beta"] != 20 {
		t.Fatalf("앞 7일 프로젝트: %v", u.PrevProjects)
	}
	if p := d.Accounts[0].Usage["today"].PrevProjects; p == nil {
		t.Fatal("빈 기간도 빈 객체여야 함")
	}
}

func TestOfficialStatus(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []store.Limit{{Source: "claude", Account: "a", ID: "claude", Window: "five_hour", Minutes: 300}, {Source: "claude", Account: "a", ID: "sonnet", Window: "seven_day", Minutes: 10080}} {
		if _, err = store.PutLimit(tx, l); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = s.SetMeta("official_status:claude:a", `{"at":1,"ok":false,"message":"로그인 만료"}`); err != nil {
		t.Fatal(err)
	}
	d, err := Build(s.DB, config.Config{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a := d.Accounts[0]
	if a.LimitsStatus != "로그인 만료" || a.LimitsNote != "" || len(a.Limits) != 2 || a.Limits[0].Kind != "5시간" || a.Limits[1].Kind != "주간" {
		t.Fatalf("%+v", a)
	}
	b, err := json.Marshal(a)
	if err != nil || !strings.Contains(string(b), `"limits_status":"로그인 만료"`) {
		t.Fatal(string(b), err)
	}
}

func TestHiddenAccountLeavesScreen(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{".claude-a", ".claude-b"} {
		if _, err = store.PutUsage(tx, store.Usage{Source: "claude", Account: id, Key: id, Model: "model-a", TS: now.Unix(), Output: 10}); err != nil {
			t.Fatal(err)
		}
		if _, err = store.PutLimit(tx, store.Limit{Source: "claude", Account: id, ID: "claude", Window: "week", Minutes: 10080, Used: 11, ResetsAt: now.Unix() + 100, ObservedAt: now.Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = tx.Exec(`INSERT INTO meta(key,value) VALUES('official_status:claude:.claude-b','{"at":1,"since":1,"ok":false,"message":"로그인 만료"}')`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	cfg := filepath.Join(home, "config.json")
	os.WriteFile(cfg, []byte(`{"timezone":"UTC","skip_auto_discovery":true,"claude":[{"home":"~/.claude-a","name":"계정 A"},{"home":"~/.claude-b","name":"계정 B","hidden":true}]}`), 0600)
	c, err := config.Load(cfg, home)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Build(s.DB, c, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range d.Failures {
		if strings.Contains(fmt.Sprintf("%+v", f), "계정 B") || strings.Contains(fmt.Sprintf("%+v", f), ".claude-b") {
			t.Fatalf("hidden account failure shown: %+v", f)
		}
	}
	if len(d.Accounts) != 1 || d.Accounts[0].Name != "계정 A" {
		names := []string{}
		for _, a := range d.Accounts {
			names = append(names, a.Name)
		}
		t.Fatalf("hidden account still shown: %v", names)
	}
}
