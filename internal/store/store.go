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
type Usage struct {
	Source, Account, Key, Model                           string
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
	for _, q := range []string{`CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT)`, `CREATE TABLE IF NOT EXISTS usage(source TEXT, account TEXT, event_key TEXT, model TEXT, ts INTEGER, input INTEGER, cached_input INTEGER, cache_write INTEGER, output INTEGER, reasoning INTEGER, PRIMARY KEY(source,account,event_key))`, `CREATE INDEX IF NOT EXISTS usage_ts ON usage(ts)`, `CREATE TABLE IF NOT EXISTS limits(source TEXT, account TEXT, limit_id TEXT, window TEXT, window_minutes INTEGER, used_percent REAL, resets_at INTEGER, plan_type TEXT, observed_at INTEGER, PRIMARY KEY(source,account,limit_id,window))`, `CREATE TABLE IF NOT EXISTS files(path TEXT PRIMARY KEY, source TEXT, account TEXT, inode INTEGER, size INTEGER, mtime_ns INTEGER, offset INTEGER, state TEXT, updated_at INTEGER)`, `PRAGMA user_version=1`} {
		if _, e = db.Exec(q); e != nil {
			db.Close()
			return nil, e
		}
	}
	return s, nil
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
	_, err := tx.Exec(`INSERT INTO usage VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(source,account,event_key) DO UPDATE SET model=excluded.model,ts=excluded.ts,input=excluded.input,cached_input=excluded.cached_input,cache_write=excluded.cache_write,output=excluded.output,reasoning=excluded.reasoning`, u.Source, u.Account, u.Key, u.Model, u.TS, u.Input, u.CachedInput, u.CacheWrite, u.Output, u.Reasoning)
	return e == sql.ErrNoRows, err
}
func PutLimit(tx *sql.Tx, l Limit) (bool, error) {
	r, e := tx.Exec(`INSERT INTO limits VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(source,account,limit_id,window) DO UPDATE SET window_minutes=excluded.window_minutes,used_percent=excluded.used_percent,resets_at=excluded.resets_at,plan_type=excluded.plan_type,observed_at=excluded.observed_at WHERE excluded.observed_at>=limits.observed_at`, l.Source, l.Account, l.ID, l.Window, l.Minutes, l.Used, l.ResetsAt, l.Plan, l.ObservedAt)
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	return n > 0, e
}
func PutFile(tx *sql.Tx, f File) error {
	_, e := tx.Exec(`INSERT INTO files VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(path) DO UPDATE SET source=excluded.source,account=excluded.account,inode=excluded.inode,size=excluded.size,mtime_ns=excluded.mtime_ns,offset=excluded.offset,state=excluded.state,updated_at=excluded.updated_at`, f.Path, f.Source, f.Account, f.Inode, f.Size, f.MtimeNS, f.Offset, f.State, f.UpdatedAt)
	return e
}
