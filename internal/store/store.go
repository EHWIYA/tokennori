// 패키지 store는 수집 결과와 파일별 진행 위치를 저장한다.
package store

import (
	"database/sql"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
)

type Store struct{ DB *sql.DB }
type File struct {
	Path, Source, Account, State            string
	Inode, Size, MtimeNS, Offset, UpdatedAt int64
}

// Usage는 응답(또는 세션·모델) 하나의 토큰 사용량이다. 모든 출처를 같은 기준으로 맞춘다.
//   - Input: 캐시를 제외한 새 입력 토큰
//   - CachedInput: 캐시에서 읽은 입력 토큰
//   - CacheWrite: 캐시에 새로 쓴 입력 토큰
//   - Output: 출력 토큰(추론 포함), Reasoning: 그중 추론 토큰
//   - Cwd: 그 응답을 만든 작업 폴더(프로젝트 구분용, 모르면 빈 값)
type Usage struct {
	Source, Account, Key, Model, Cwd                      string
	TS, Input, CachedInput, CacheWrite, Output, Reasoning int64
}
type Limit struct {
	Source, Account, ID, Window, Plan string
	Minutes, ResetsAt, ObservedAt     int64
	Used                              float64
}

func Open(path string) (*Store, error) {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, e
	}
	// 사용 기록이 담기므로 본인만 읽게 만든다(WAL 보조 파일도 같은 권한을 따른다).
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	f.Close()
	// PRAGMA는 연결마다 적용되도록 DSN에 넣는다(연결이 다시 열려도 유지).
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, e := sql.Open("sqlite", dsn)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	s := &Store{db}
	for _, q := range []string{`CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT)`, `CREATE TABLE IF NOT EXISTS usage(source TEXT, account TEXT, event_key TEXT, model TEXT, ts INTEGER, input INTEGER, cached_input INTEGER, cache_write INTEGER, output INTEGER, reasoning INTEGER, cwd TEXT NOT NULL DEFAULT '', PRIMARY KEY(source,account,event_key))`, `CREATE INDEX IF NOT EXISTS usage_ts ON usage(ts)`, `CREATE TABLE IF NOT EXISTS limits(source TEXT, account TEXT, limit_id TEXT, window TEXT, window_minutes INTEGER, used_percent REAL, resets_at INTEGER, plan_type TEXT, observed_at INTEGER, PRIMARY KEY(source,account,limit_id,window))`, `CREATE TABLE IF NOT EXISTS files(path TEXT PRIMARY KEY, source TEXT, account TEXT, inode INTEGER, size INTEGER, mtime_ns INTEGER, offset INTEGER, state TEXT, updated_at INTEGER)`, `CREATE TABLE IF NOT EXISTS limit_history(source TEXT, account TEXT, limit_id TEXT, window TEXT, slot INTEGER, used_percent REAL, resets_at INTEGER, observed_at INTEGER, PRIMARY KEY(source,account,limit_id,window,slot))`, `CREATE TABLE IF NOT EXISTS official_periods(source TEXT,account TEXT,limit_id TEXT,window TEXT,anchor INTEGER,resets_at INTEGER,observed_at INTEGER,used REAL,PRIMARY KEY(source,account,limit_id,window,anchor))`, `CREATE TABLE IF NOT EXISTS push_subs(endpoint TEXT PRIMARY KEY, p256dh TEXT NOT NULL, auth TEXT NOT NULL, origin TEXT NOT NULL, created_at INTEGER NOT NULL)`, `CREATE TABLE IF NOT EXISTS push_sent(limit_key TEXT PRIMARY KEY, resets_at INTEGER NOT NULL, level INTEGER NOT NULL, sent_at INTEGER NOT NULL)`} {
		if _, e = db.Exec(q); e != nil {
			db.Close()
			return nil, e
		}
	}
	if e = s.upgrade(); e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}

// upgrade는 예전 DB를 지금 구조로 올린다.
// 버전 2: usage에 cwd 열을 더하고, 파일 진행 위치를 지워 기존 기록을 한 번 다시 읽어 폴더를 채운다.
// 다시 읽어도 같은 키로 덮어쓰므로 건수·합계는 바뀌지 않는다.
func (s *Store) upgrade() error {
	var version int
	if e := s.DB.QueryRow(`PRAGMA user_version`).Scan(&version); e != nil {
		return e
	}
	if version >= 2 {
		return nil
	}
	has := false
	rows, e := s.DB.Query(`SELECT name FROM pragma_table_info('usage')`)
	if e != nil {
		return e
	}
	for rows.Next() {
		var name string
		if e = rows.Scan(&name); e != nil {
			rows.Close()
			return e
		}
		has = has || name == "cwd"
	}
	rows.Close()
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if !has {
		for _, q := range []string{`ALTER TABLE usage ADD COLUMN cwd TEXT NOT NULL DEFAULT ''`, `DELETE FROM files`} {
			if _, e = tx.Exec(q); e != nil {
				return e
			}
		}
	}
	if _, e = tx.Exec(`PRAGMA user_version=2`); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Close() error { return s.DB.Close() }

// SetMeta는 수집 시각 같은 작은 값을 저장한다.
func (s *Store) SetMeta(key, value string) error {
	_, e := s.DB.Exec(`INSERT INTO meta VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return e
}
func (s *Store) File(path string) (File, error) {
	var f File
	e := s.DB.QueryRow(`SELECT path,source,account,inode,size,mtime_ns,offset,state,updated_at FROM files WHERE path=?`, path).Scan(&f.Path, &f.Source, &f.Account, &f.Inode, &f.Size, &f.MtimeNS, &f.Offset, &f.State, &f.UpdatedAt)
	return f, e
}
func PutUsage(tx *sql.Tx, u Usage) (bool, error) {
	var exists int
	e := tx.QueryRow(`SELECT 1 FROM usage WHERE source=? AND account=? AND event_key=?`, u.Source, u.Account, u.Key).Scan(&exists)
	if e != nil && e != sql.ErrNoRows {
		return false, e
	}
	_, err := tx.Exec(`INSERT INTO usage(source,account,event_key,model,ts,input,cached_input,cache_write,output,reasoning,cwd) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(source,account,event_key) DO UPDATE SET model=excluded.model,ts=excluded.ts,input=excluded.input,cached_input=excluded.cached_input,cache_write=excluded.cache_write,output=excluded.output,reasoning=excluded.reasoning,cwd=excluded.cwd`, u.Source, u.Account, u.Key, u.Model, u.TS, u.Input, u.CachedInput, u.CacheWrite, u.Output, u.Reasoning, u.Cwd)
	return e == sql.ErrNoRows, err
}

// HistorySlot은 한도 기록 한 칸의 길이(초)다. 칸마다 마지막 값 하나만 남긴다.
const HistorySlot = 300

// PutLimit은 한도의 최신 값을 갱신하고, 같은 값을 5분 칸 기록에도 남긴다.
// 기록은 최신 값보다 오래된 관측이어도 그 칸에서 가장 나중 값이면 남긴다.
func PutLimit(tx *sql.Tx, l Limit) (bool, error) {
	if l.ObservedAt > 0 {
		if _, e := tx.Exec(`INSERT INTO limit_history VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(source,account,limit_id,window,slot) DO UPDATE SET used_percent=excluded.used_percent,resets_at=excluded.resets_at,observed_at=excluded.observed_at WHERE excluded.observed_at>=limit_history.observed_at`, l.Source, l.Account, l.ID, l.Window, l.ObservedAt/HistorySlot, l.Used, l.ResetsAt, l.ObservedAt); e != nil {
			return false, e
		}
	}
	r, e := tx.Exec(`INSERT INTO limits VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(source,account,limit_id,window) DO UPDATE SET window_minutes=excluded.window_minutes,used_percent=excluded.used_percent,resets_at=excluded.resets_at,plan_type=excluded.plan_type,observed_at=excluded.observed_at WHERE excluded.observed_at>=limits.observed_at`, l.Source, l.Account, l.ID, l.Window, l.Minutes, l.Used, l.ResetsAt, l.Plan, l.ObservedAt)
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	return n > 0, e
}

// PruneHistory는 before보다 먼저 관측한 한도 기록을 지운다.
func (s *Store) PruneHistory(before int64) error {
	if _, err := s.DB.Exec(`DELETE FROM official_periods WHERE resets_at<?`, before); err != nil {
		return err
	}
	_, e := s.DB.Exec(`DELETE FROM limit_history WHERE observed_at<?`, before)
	return e
}
func PutFile(tx *sql.Tx, f File) error {
	_, e := tx.Exec(`INSERT INTO files VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(path) DO UPDATE SET source=excluded.source,account=excluded.account,inode=excluded.inode,size=excluded.size,mtime_ns=excluded.mtime_ns,offset=excluded.offset,state=excluded.state,updated_at=excluded.updated_at`, f.Path, f.Source, f.Account, f.Inode, f.Size, f.MtimeNS, f.Offset, f.State, f.UpdatedAt)
	return e
}

// PushSub는 알림을 받을 휴대폰(브라우저) 하나다.
type PushSub struct {
	Endpoint, P256dh, Auth, Origin string
	CreatedAt                      int64
}

// MaxPushSubs는 저장하는 구독 수 상한이다. 넘으면 가장 오래된 것부터 지운다.
const MaxPushSubs = 10

// PutPushSub는 구독을 저장(같은 주소면 바꿈)하고 상한을 지킨다.
func (s *Store) PutPushSub(p PushSub) error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`INSERT INTO push_subs VALUES(?,?,?,?,?) ON CONFLICT(endpoint) DO UPDATE SET p256dh=excluded.p256dh,auth=excluded.auth,origin=excluded.origin,created_at=excluded.created_at`, p.Endpoint, p.P256dh, p.Auth, p.Origin, p.CreatedAt); e != nil {
		return e
	}
	if _, e = tx.Exec(`DELETE FROM push_subs WHERE endpoint NOT IN (SELECT endpoint FROM push_subs ORDER BY created_at DESC, endpoint LIMIT ?)`, MaxPushSubs); e != nil {
		return e
	}
	return tx.Commit()
}

// DeletePushSub는 구독을 지운다(사용자가 끄거나 푸시 서버가 끝났다고 할 때).
func (s *Store) DeletePushSub(endpoint string) error {
	_, e := s.DB.Exec(`DELETE FROM push_subs WHERE endpoint=?`, endpoint)
	return e
}

// PushSubs는 저장된 구독을 모두 돌려준다.
func (s *Store) PushSubs() ([]PushSub, error) {
	rows, e := s.DB.Query(`SELECT endpoint,p256dh,auth,origin,created_at FROM push_subs ORDER BY created_at`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []PushSub
	for rows.Next() {
		var p PushSub
		if e = rows.Scan(&p.Endpoint, &p.P256dh, &p.Auth, &p.Origin, &p.CreatedAt); e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PushSent는 그 한도에 마지막으로 보낸 알림(초기화 시각, 단계)이다. 없으면 ok가 false다.
func (s *Store) PushSent(key string) (resets int64, level int, ok bool, err error) {
	err = s.DB.QueryRow(`SELECT resets_at,level FROM push_sent WHERE limit_key=?`, key).Scan(&resets, &level)
	if err == sql.ErrNoRows {
		return 0, 0, false, nil
	}
	return resets, level, err == nil, err
}

// PutPushSent는 보낸 알림을 기록한다.
func (s *Store) PutPushSent(key string, resets int64, level int, at int64) error {
	_, e := s.DB.Exec(`INSERT INTO push_sent VALUES(?,?,?,?) ON CONFLICT(limit_key) DO UPDATE SET resets_at=excluded.resets_at,level=excluded.level,sent_at=excluded.sent_at`, key, resets, level, at)
	return e
}
