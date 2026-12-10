package main

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
)

// 월요일 08시 이후 수집이면 자정 경계를 돌려준다. 조용한 시간에는 호출자가 보류한다.
func weeklyBoundary(now time.Time, zone string) (time.Time, error) {
	if zone == "" {
		zone = "Asia/Seoul"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, err
	}
	t := now.In(loc)
	if t.Weekday() != time.Monday || t.Hour() < 8 {
		return time.Time{}, nil
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc), nil
}

func weeklyMessage(db *sql.DB, d web.Data, c config.Config, end, now time.Time) (push.Message, error) {
	start := end.AddDate(0, 0, -7)
	hide, hideArgs := c.HiddenFilter()
	var count int64
	var output sql.NullInt64
	err := db.QueryRow("SELECT count(*),sum(output) FROM usage WHERE ts>=? AND ts<?"+hide, append([]any{start.Unix(), end.Unix()}, hideArgs...)...).Scan(&count, &output)
	if err != nil {
		return push.Message{}, err
	}
	usage := "사용 기록 없음"
	if count > 0 {
		usage = fmt.Sprintf("사용 %d건 · 출력 %d 토큰", count, output.Int64)
	}
	var remaining sql.NullFloat64
	var closed, known int
	// CASE의 NULL은 평균에서 제외된다. 확인한 0%는 평균과 건수 모두에 들어간다.
	err = db.QueryRow(`SELECT count(*),count(leftover),avg(leftover) FROM
 (SELECT CASE WHEN resets_at-observed_at BETWEEN 0 AND ? THEN 100-used END AS leftover
 FROM official_periods WHERE resets_at>=? AND resets_at<?`+hide+`)`, append([]any{store.EndObservationSeconds, start.Unix(), end.Unix()}, hideArgs...)...).Scan(&closed, &known, &remaining)
	if err != nil {
		return push.Message{}, err
	}
	limits := "종료 한도 기록 없음"
	if closed > 0 {
		limits = fmt.Sprintf("종료 잔여율 확인 불가 %d건", closed-known)
		if remaining.Valid {
			limits = fmt.Sprintf("공식 마지막 잔여율 평균 %.1f%% (%d건)", remaining.Float64, known)
			if closed > known {
				limits += fmt.Sprintf(" · 확인 불가 %d건", closed-known)
			}
		}
	}
	var picks []string
	for _, a := range d.FreshAdvice(now.Unix()) {
		if a.State == "go" {
			picks = append(picks, a.Tool+" "+a.Account)
		} else {
			picks = append(picks, a.Tool+" 대기")
		}
	}
	advice := "이번 주 추천 확인 불가"
	if len(picks) > 0 {
		advice = "이번 주 추천 " + strings.Join(picks, ", ")
	}
	return push.Message{Title: "지난주 요약 · " + start.Format("01/02") + "~" + end.AddDate(0, 0, -1).Format("01/02"), Body: strings.Join([]string{usage, limits, advice}, " · "), Tag: "weekly-summary"}, nil
}
