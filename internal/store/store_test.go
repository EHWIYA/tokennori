package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func historyRows(t *testing.T, s *Store) [][2]float64 {
	t.Helper()
	rows, err := s.DB.Query(`SELECT slot,used_percent FROM limit_history ORDER BY slot`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out [][2]float64
	for rows.Next() {
		var slot int64
		var used float64
		if err = rows.Scan(&slot, &used); err != nil {
			t.Fatal(err)
		}
		out = append(out, [2]float64{float64(slot), used})
	}
	return out
}

func TestLimitHistory(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := int64(3000 * 300) // 5분 칸 경계
	put := func(observed int64, used float64) {
		tx, err := s.DB.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = PutLimit(tx, Limit{Source: "codex", Account: "a", ID: "codex", Window: "week", Minutes: 10080, Used: used, ResetsAt: base + 86400, ObservedAt: observed}); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	put(base+10, 5)
	put(base+200, 6)  // 같은 5분 칸: 나중 값으로 바뀜
	put(base+100, 99) // 같은 칸의 더 오래된 값: 무시
	put(base+300, 7)  // 다음 칸
	put(0, 50)        // 시각 없는 값: 기록하지 않음
	if got := historyRows(t, s); len(got) != 2 || got[0] != [2]float64{3000, 6} || got[1] != [2]float64{3001, 7} {
		t.Fatalf("기록: %v", got)
	}
	if err = s.PruneHistory(base + 300); err != nil {
		t.Fatal(err)
	}
	if got := historyRows(t, s); len(got) != 1 || got[0][0] != 3001 {
		t.Fatalf("지운 뒤: %v", got)
	}
}

// 버전 1 DB(cwd 열 없음)를 열면 열을 더하고, 기존 기록을 다시 읽도록 파일 위치를 지운다.
func TestUpgradeToCwd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE usage(source TEXT, account TEXT, event_key TEXT, model TEXT, ts INTEGER, input INTEGER, cached_input INTEGER, cache_write INTEGER, output INTEGER, reasoning INTEGER, PRIMARY KEY(source,account,event_key)); INSERT INTO usage VALUES('codex','a','k','m',1,2,3,4,5,6); CREATE TABLE files(path TEXT PRIMARY KEY, source TEXT, account TEXT, inode INTEGER, size INTEGER, mtime_ns INTEGER, offset INTEGER, state TEXT, updated_at INTEGER); INSERT INTO files VALUES('/x','codex','a',1,10,1,10,'',1); PRAGMA user_version=1`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var files, version, output int
	var cwd string
	s.DB.QueryRow(`SELECT count(*) FROM files`).Scan(&files)
	s.DB.QueryRow(`PRAGMA user_version`).Scan(&version)
	if err = s.DB.QueryRow(`SELECT output,cwd FROM usage`).Scan(&output, &cwd); err != nil || output != 5 || cwd != "" || files != 0 || version != 2 {
		t.Fatalf("output %d cwd %q files %d version %d %v", output, cwd, files, version, err)
	}
	// 다시 열어도 파일 위치는 그대로(한 번만 다시 읽는다)
	tx, _ := s.DB.Begin()
	PutFile(tx, File{Path: "/y", Source: "codex"})
	tx.Commit()
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.DB.QueryRow(`SELECT count(*) FROM files`).Scan(&files)
	if files != 1 {
		t.Fatalf("두 번째 열기에서 지움: %d", files)
	}
}

func TestPushTables(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "fake.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < MaxPushSubs+2; i++ {
		if err = s.PutPushSub(PushSub{Endpoint: string(rune('a' + i)), P256dh: "k", Auth: "a", Origin: "o", CreatedAt: int64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	subs, err := s.PushSubs()
	if err != nil || len(subs) != MaxPushSubs || subs[0].Endpoint != "c" {
		t.Fatalf("상한·오래된 것부터 지움: %d %v", len(subs), err)
	}
	if err = s.DeletePushSub("c"); err != nil {
		t.Fatal(err)
	}
	if subs, _ = s.PushSubs(); len(subs) != MaxPushSubs-1 {
		t.Fatal("지우기 실패")
	}
	if _, _, ok, err := s.PushSent("k"); ok || err != nil {
		t.Fatal("없는 기록", err)
	}
	s.PutPushSent("k", 100, 1, 5)
	s.PutPushSent("k", 100, 2, 6)
	if r, lv, ok, err := s.PushSent("k"); !ok || err != nil || r != 100 || lv != 2 {
		t.Fatal(r, lv, ok, err)
	}
}
