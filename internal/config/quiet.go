package config

import (
	"fmt"
	"strings"
	"time"
)

// QuietAt은 지정한 시간대의 시작 분을 포함하고 종료 분은 제외한다.
func QuietAt(spec, zone string, now time.Time) (bool, error) {
	if spec == "off" {
		return false, nil
	}
	if spec == "" {
		spec = "00:00-08:00"
	}
	if zone == "" {
		zone = "Asia/Seoul"
	}
	start, end, ok := strings.Cut(spec, "-")
	a, ae := time.Parse("15:04", start)
	b, be := time.Parse("15:04", end)
	if !ok || ae != nil || be != nil || a.Equal(b) {
		return false, fmt.Errorf("quiet_hours는 00:00-08:00 형식 또는 off로 지정하세요")
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return false, err
	}
	minute := func(t time.Time) int { return t.Hour()*60 + t.Minute() }
	n, x, y := minute(now.In(loc)), minute(a), minute(b)
	if x < y {
		return n >= x && n < y, nil
	}
	return n >= x || n < y, nil
}
