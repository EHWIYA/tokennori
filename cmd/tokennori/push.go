package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
)

// pushKeyPath는 알림 서명 키 파일이다. DB와 같은 폴더(본인만 읽음)에 둔다.
func pushKeyPath(db string) string { return filepath.Join(filepath.Dir(db), "push-vapid.json") }

type messageSender interface {
	Send(push.Subscription, push.Message, time.Time) (int, error)
}

type alert struct {
	key     string
	period  int64
	level   int
	failure bool
	message push.Message
}

func (a alert) matches(period int64) bool {
	if a.failure {
		return period == a.period
	}
	return math.Abs(float64(period-a.period)) <= 600
}

func activeAlerts(d web.Data, now int64) []alert {
	var out []alert
	for _, f := range d.Failures {
		if f.At <= 0 || now < f.At || now-f.At > 1800 {
			continue
		}
		out = append(out, alert{f.Key, f.Since, 1, true, push.Message{Title: f.Account + " 공식 한도 확인 불가", Body: f.Message, Tag: f.Key}})
	}
	for _, a := range d.Accounts {
		for _, l := range a.Limits {
			key := l.Key()
			pl := l.PushLimit(a.Name)
			if lv := push.Level(pl, now); lv > 0 {
				out = append(out, alert{key, l.Resets, lv, false, push.Text(pl, lv, now)})
			}
			if push.DecideExpire(pl, nil, now) {
				out = append(out, alert{key + "|expire", l.Resets, 1, false, push.ExpireText(pl, now)})
			}
		}
	}
	return out
}

func (a alert) sent(s *store.Store, key string) (bool, error) {
	period, level, found, err := s.PushSent(key)
	return found && a.matches(period) && level >= a.level, err
}

func notify(s *store.Store, sender messageSender, d web.Data, c config.Config, now time.Time, errout io.Writer) {
	if err := deliverAlerts(s, sender, d, c, now); err != nil {
		fmt.Fprintln(errout, "알림 처리:", err)
	}
}

type deferredAlert struct{ Period, At int64 }

func deliverAlerts(s *store.Store, sender messageSender, d web.Data, c config.Config, now time.Time) error {
	subs, err := s.PushSubs()
	if err != nil || len(subs) == 0 {
		return err
	}
	quiet, err := config.QuietAt(c.QuietHours, c.Timezone, now)
	if err != nil {
		return err
	}
	ready, next, err := scheduledAlerts(s, activeAlerts(d, now.Unix()), quiet, now)
	if err != nil {
		return err
	}

	var week time.Time
	var weekly push.Message
	if !quiet {
		week, err = weeklyBoundary(now, c.Timezone)
		if err != nil {
			return err
		}
	}
	delivered := map[string]bool{}
	failed := map[string]bool{}
	var firstError error
	for _, sub := range subs {
		prefix := fmt.Sprintf("receipt:%x:", sha256.Sum256([]byte(sub.Endpoint)))
		var summary []alert
		gone := false
		send := func(msg push.Message, items []alert) error {
			if d.UrgentUntil != nil {
				msg.UrgentUntil = &d.UrgentUntil
			}
			status, err := sender.Send(push.Subscription{Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth, Origin: sub.Origin}, msg, now)
			if status == http.StatusGone || status == http.StatusNotFound {
				gone = true
				return s.DeletePushSub(sub.Endpoint)
			}
			if err != nil {
				for _, a := range items {
					failed[a.key] = true
				}
				if firstError == nil {
					firstError = fmt.Errorf("전송 실패 (HTTP %d)", status)
				}
				return nil
			}
			tx, err := s.DB.Begin()
			if err != nil {
				return err
			}
			defer tx.Rollback()
			for _, a := range items {
				delivered[a.key] = true
				if _, err = tx.Exec("INSERT OR REPLACE INTO push_sent VALUES(?,?,?,?)", prefix+a.key, a.period, a.level, now.Unix()); err != nil {
					return err
				}
			}
			return tx.Commit()
		}
		for _, a := range ready {
			sent, err := a.sent(s, prefix+a.key)
			if err != nil {
				return err
			}
			if sent {
				delivered[a.key] = true
				continue
			}
			if _, ok := next[a.key]; ok {
				summary = append(summary, a)
				continue
			}
			if err = send(a.message, []alert{a}); err != nil {
				return err
			}
			if gone {
				break
			}
		}
		if !gone && len(summary) > 0 {
			var titles []string
			for _, a := range summary[:min(3, len(summary))] {
				titles = append(titles, a.message.Title)
			}
			msg := push.Message{Title: fmt.Sprintf("밤사이 알림 %d건", len(summary)), Body: strings.Join(titles, " · "), Tag: "quiet-summary"}
			if err = send(msg, summary); err != nil {
				return err
			}
		}
		if !gone && !week.IsZero() {
			a := alert{key: "weekly-summary", period: week.Unix(), level: 1}
			sent, err := a.sent(s, prefix+a.key)
			if err != nil {
				return err
			}
			if !sent {
				if weekly.Tag == "" {
					weekly, err = weeklyMessage(s.DB, d, c, week, now)
					if err != nil {
						return err
					}
				}
				if err = send(weekly, []alert{a}); err != nil {
					return err
				}
			}
		}
	}
	for _, a := range ready {
		if delivered[a.key] && !failed[a.key] {
			if err = s.PutPushSent(a.key, a.period, a.level, now.Unix()); err != nil {
				return err
			}
		}
	}
	return firstError
}

// 보류 중인 알림도 매 수집에서 다시 판단한다. 이미 해소됐거나 기간이 바뀌면 제외한다.
func scheduledAlerts(s *store.Store, current []alert, quiet bool, now time.Time) ([]alert, map[string]deferredAlert, error) {
	const metaKey = "quiet_pending"
	var raw string
	pending := map[string]deferredAlert{}
	err := s.DB.QueryRow("SELECT value FROM meta WHERE key=?", metaKey).Scan(&raw)
	if err == nil {
		if err = json.Unmarshal([]byte(raw), &pending); err != nil {
			return nil, nil, err
		}
	} else if err != sql.ErrNoRows {
		return nil, nil, err
	}
	next := map[string]deferredAlert{}
	var ready []alert
	for _, a := range current {
		sent, err := a.sent(s, a.key)
		if err != nil {
			return nil, nil, err
		}
		if sent {
			continue
		}
		if a.level == 1 {
			if quiet {
				next[a.key] = deferredAlert{a.period, now.Unix()}
				continue
			}
			if p, ok := pending[a.key]; ok && a.matches(p.Period) && now.Unix()-p.At <= 86400 {
				next[a.key] = p
			}
		}
		ready = append(ready, a)
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return nil, nil, err
	}
	if string(encoded) != raw && (len(next) > 0 || raw != "") {
		if err = s.SetMeta(metaKey, string(encoded)); err != nil {
			return nil, nil, err
		}
	}

	return ready, next, nil
}
