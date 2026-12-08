package store

import "database/sql"

const EndObservationSeconds = 600

// EndObservation은 초기화 전 마지막 공식 관측이다. 10분 넘게 비면 잔여율을 비워 둔다.
type EndObservation struct {
	Reset     int64    `json:"reset"`
	At        int64    `json:"at"`
	Remaining *float64 `json:"remaining"`
}

func ObservePeriod(tx *sql.Tx, l Limit) error {
	if l.ObservedAt <= 0 || l.ObservedAt > l.ResetsAt {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO official_periods(source,account,limit_id,window,anchor,resets_at,observed_at,used)
 VALUES(?,?,?,?,COALESCE((SELECT anchor FROM official_periods WHERE source=? AND account=? AND limit_id=? AND window=? AND anchor BETWEEN ? AND ? ORDER BY abs(anchor-?) LIMIT 1),?),?,?,?)
 ON CONFLICT(source,account,limit_id,window,anchor) DO UPDATE SET
 resets_at=excluded.resets_at,observed_at=excluded.observed_at,used=excluded.used
 WHERE excluded.observed_at>=official_periods.observed_at`, l.Source, l.Account, l.ID, l.Window, l.Source, l.Account, l.ID, l.Window, l.ResetsAt-600, l.ResetsAt+600, l.ResetsAt, l.ResetsAt, l.ResetsAt, l.ObservedAt, l.Used)
	return err
}

func ClosedPeriods(tx *sql.Tx, l Limit, now int64) ([]EndObservation, error) {
	rows, err := tx.Query(`SELECT resets_at,observed_at,used FROM official_periods WHERE source=? AND account=? AND limit_id=? AND window=? AND resets_at>? AND resets_at<=? ORDER BY resets_at DESC LIMIT 4`, l.Source, l.Account, l.ID, l.Window, now-28*86400, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EndObservation
	for rows.Next() {
		var p EndObservation
		var used float64
		if err := rows.Scan(&p.Reset, &p.At, &used); err != nil {
			return nil, err
		}
		if p.Reset-p.At <= EndObservationSeconds {
			remaining := 100 - used
			p.Remaining = &remaining
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
