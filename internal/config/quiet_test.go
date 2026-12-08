package config

import (
	"testing"
	"time"
)

func TestQuietHours(t *testing.T) {
	for _, tc := range []struct {
		spec, zone, utc string
		want            bool
	}{
		{"", "", "15:00", true}, {"", "", "23:00", false},
		{"23:30-07:00", "Asia/Seoul", "14:29", false}, {"23:30-07:00", "Asia/Seoul", "14:30", true},
		{"off", "Asia/Seoul", "16:00", false}, {"", "UTC", "00:00", true},
	} {
		at, err := time.Parse("15:04", tc.utc)
		if err != nil {
			t.Fatal(err)
		}
		got, err := QuietAt(tc.spec, tc.zone, at.AddDate(2026, 0, 0))
		if err != nil || got != tc.want {
			t.Errorf("%+v: %v %v", tc, got, err)
		}
	}
	for _, spec := range []string{"24:99-01:00", "08:00-08:00", "night"} {
		if _, err := QuietAt(spec, "UTC", time.Time{}); err == nil {
			t.Error(spec)
		}
	}
}
