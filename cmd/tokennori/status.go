package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
)

func commonFlags(fs *flag.FlagSet) (*string, *string, *string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, nil, err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	return fs.String("home", home, "자동 찾기 홈 폴더"), fs.String("config", config.DefaultPath(home, os.Getenv("XDG_CONFIG_HOME"), ".config"), "설정 파일"), fs.String("db", filepath.Join(data, "tokennori", "tokennori.db"), "저장소 파일"), nil
}

func runStatus(args []string, out, errout io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(errout)
	home, cfg, path, err := commonFlags(fs)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	tz := fs.String("tz", "", "시간대")
	raw := fs.Bool("raw", false, "숫자 전체 표시")
	nowFlag := fs.String("now", "", "현재 시각 (테스트용)")
	if err = fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(errout, "알 수 없는 인자:", fs.Arg(0))
		return 1
	}
	c, err := config.Load(*cfg, *home)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	zone := c.Timezone
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "tz" {
			zone = *tz
		}
	})
	loc := time.Local
	if zone != "" {
		loc, err = time.LoadLocation(zone)
		if err != nil {
			fmt.Fprintln(errout, "시간대 오류:", err)
			return 1
		}
	}
	now := time.Now()
	if *nowFlag != "" {
		now, err = time.Parse(time.RFC3339, *nowFlag)
		if err != nil {
			fmt.Fprintln(errout, "현재 시각 오류:", err)
			return 1
		}
	}
	now = now.In(loc)
	if _, err = os.Stat(*path); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(errout, "아직 수집 기록이 없습니다. tokennori collect를 먼저 실행하세요.")
		return 1
	} else if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	absolute, err := filepath.Abs(*path)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	dsn := (&url.URL{Scheme: "file", Path: absolute, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	defer tx.Rollback()
	if err = writeStatus(tx, out, c, now, *raw); err != nil {
		fmt.Fprintln(errout, "상태 읽기:", err)
		return 1
	}
	return 0
}

func relative(d time.Duration, future bool) string {
	if d < 0 {
		d = 0
	}
	m := int64(d / time.Minute)
	if future {
		if m >= 1440 {
			return fmt.Sprintf("%d일 %d시간 뒤", m/1440, m%1440/60)
		}
		if m >= 60 {
			return fmt.Sprintf("%d시간 %d분 뒤", m/60, m%60)
		}
		return fmt.Sprintf("%d분 뒤", m)
	}
	if m >= 1440 {
		return fmt.Sprintf("%d일 전", m/1440)
	}
	if m >= 60 {
		return fmt.Sprintf("%d시간 전", m/60)
	}
	return fmt.Sprintf("%d분 전", m)
}
func windowName(n int64) string {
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
func comma(n int64) string {
	s := fmt.Sprint(n)
	start := 0
	if strings.HasPrefix(s, "-") {
		start = 1
	}
	for i := len(s) - 3; i > start; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
func number(n int64, raw bool) string {
	if raw || n < 10000 {
		return comma(n)
	}
	if n >= 100000000 {
		return fmt.Sprintf("%.2f억", float64(n)/100000000)
	}
	return fmt.Sprintf("%.1f만", float64(n)/10000)
}
func writeStatus(tx *sql.Tx, out io.Writer, c config.Config, now time.Time, raw bool) error {
	fmt.Fprintf(out, "Tokennori 상태 — %s (%s)\n\n[한도] 회사가 준 값만 표시\n", now.Format("2006-01-02 15:04"), now.Location())
	w := newTable(out)
	fmt.Fprintln(w, "출처\t계정\t도구\t종류\t사용\t초기화\t기준 시각")
	rows, err := tx.Query(`SELECT source,account,limit_id,window_minutes,used_percent,resets_at,observed_at FROM limits ORDER BY source,account,limit_id,window_minutes`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var source, account, id string
		var mins, reset, observed int64
		var used float64
		if err = rows.Scan(&source, &account, &id, &mins, &used, &reset, &observed); err != nil {
			rows.Close()
			return err
		}
		if c.Hidden(source, account) {
			continue
		}
		kind := windowName(mins)
		if id != "codex" && id != "claude" {
			kind += " (" + id + ")"
		}
		r := time.Unix(reset, 0).In(now.Location())
		o := time.Unix(observed, 0).In(now.Location())
		percent := fmt.Sprintf("%.0f%%", used)
		resetText := r.Format("01-02 15:04") + " (" + relative(r.Sub(now), true) + ")"
		if r.Before(now) {
			percent = "-"
			resetText = "초기화됨 — 새 값 대기"
		}
		obs := o.Format("01-02 15:04") + " (" + relative(now.Sub(o), false) + ")"
		if now.Sub(o) > 24*time.Hour {
			obs += " ⚠ 오래됨"
		}
		name, tool := c.Label(source, account)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", source, name, tool, kind, percent, resetText, obs)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if err = w.Flush(); err != nil {
		return err
	}
	rows, err = tx.Query(`SELECT key,value FROM meta WHERE key LIKE 'official_status:%' ORDER BY key`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key, value string
		if err = rows.Scan(&key, &value); err != nil {
			rows.Close()
			return err
		}
		parts := strings.SplitN(key, ":", 3)
		var status struct {
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}
		if len(parts) == 3 && !c.Hidden(parts[1], parts[2]) && json.Unmarshal([]byte(value), &status) == nil && !status.OK && status.Message != "" {
			name, _ := c.Label(parts[1], parts[2])
			fmt.Fprintf(out, "%s: 공식 값 확인 불가: %s — 마지막으로 받은 값을 보여 줘요\n", name, status.Message)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for _, p := range []struct {
		name  string
		start time.Time
	}{{"오늘", today}, {"최근 7일", today.AddDate(0, 0, -6)}} {
		fmt.Fprintf(out, "\n[토큰] %s (%s 00:00부터)\n", p.name, p.start.Format("01-02"))
		w = newTable(out)
		fmt.Fprintln(w, "출처\t계정\t도구\t모델\t건수\t새 입력\t캐시 읽기\t캐시 쓰기\t출력")
		rows, err = tx.Query(`SELECT source,account,model,COUNT(*),SUM(input),SUM(cached_input),SUM(cache_write),SUM(output) FROM usage WHERE ts>=? AND ts<=? GROUP BY source,account,model ORDER BY source,account,SUM(output) DESC,model`, p.start.Unix(), now.Unix())
		if err != nil {
			return err
		}
		var total [5]int64
		count := 0
		for rows.Next() {
			var source, account, model string
			var n [5]int64
			if err = rows.Scan(&source, &account, &model, &n[0], &n[1], &n[2], &n[3], &n[4]); err != nil {
				rows.Close()
				return err
			}
			if c.Hidden(source, account) {
				continue
			}
			for i := range n {
				total[i] += n[i]
			}
			name, tool := c.Label(source, account)
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", source, name, tool, model, number(n[0], raw), number(n[1], raw), number(n[2], raw), number(n[3], raw), number(n[4], raw))
			count++
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if count == 0 {
			fmt.Fprintln(w, "기록 없음")
		} else {
			fmt.Fprintf(w, "합계\t\t\t\t%s\t%s\t%s\t%s\t%s\n", number(total[0], raw), number(total[1], raw), number(total[2], raw), number(total[3], raw), number(total[4], raw))
		}
		if err = w.Flush(); err != nil {
			return err
		}
	}
	fmt.Fprintln(out, "\n건수: Codex·Claude는 응답 수, Hermes는 세션·모델 묶음 수. 새 입력은 캐시를 뺀 입력.")
	// 마지막 수집 시각: collect가 남긴 값(예전 DB면 파일 갱신 시각으로 대신한다).
	var last sql.NullInt64
	if err = tx.QueryRow(`SELECT CAST(value AS INTEGER) FROM meta WHERE key='last_collect'`).Scan(&last); err != nil && err != sql.ErrNoRows && !strings.Contains(err.Error(), "no such table") {
		return err
	}
	if !last.Valid {
		if err = tx.QueryRow(`SELECT MAX(updated_at) FROM files`).Scan(&last); err != nil {
			return err
		}
	}
	if !last.Valid {
		_, err = fmt.Fprintln(out, "\n마지막 수집: 기록 없음")
		return err
	}
	t := time.Unix(last.Int64, 0).In(now.Location())
	warning := ""
	if now.Sub(t) > 30*time.Minute {
		warning = " ⚠ 수집이 멈췄을 수 있음"
	}
	_, err = fmt.Fprintf(out, "\n마지막 수집: %s (%s)%s\n", t.Format("01-02 15:04"), relative(now.Sub(t), false), warning)
	return err
}
