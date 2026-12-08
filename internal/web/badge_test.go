package web

import "testing"

func TestUrgentDeadlines(t *testing.T) {
	now := int64(10000)
	limits := []Limit{
		{Minutes: 300, Used: 90, Observed: now, Resets: now + 90},
		{Minutes: 10080, Pace: "danger", Observed: now - 1800, Resets: now + 90},
		{Minutes: 10080, Pace: "fast", Observed: now, Resets: now + 90},
		{Minutes: 300, Pace: "danger", Used: 89, Observed: now, Resets: now + 90},
		{Minutes: 300, Used: 95, Observed: now, Resets: now},
		{Minutes: 300, Used: 95, Observed: now - 1801, Resets: now + 90},
		{Minutes: 300, Used: 95, Observed: now, Resets: now + 90, unconfirmed: true},
	}
	got := urgentDeadlines([]*Account{{Limits: limits}}, now)
	if len(got) != 2 || got[0] != now+90 || got[1] != now+1 {
		t.Fatal(got)
	}
}
