// 패키지 hermes는 Hermes의 누적 사용량을 읽는다.
package hermes

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

type Result struct {
	Rows, Added int
	Errors      []error
}
type state struct {
	LastSeen float64 `json:"last_seen"`
}

func Collect(s *store.Store, a config.Account) (Result, error) {
	var out Result
	path := filepath.Join(a.Home, "state.db")
	info, e := os.Stat(path)
	if e != nil || !info.Mode().IsRegular() {
		out.Errors = append(out.Errors, fmt.Errorf("확인 불가: %s: DB 파일을 읽을 수 없음", path))
		return out, nil
	}
	uri := (&url.URL{Scheme: "file", Path: path}).String() + "?mode=ro&_pragma=busy_timeout(5000)"
	db, e := sql.Open("sqlite", uri)
	if e != nil {
		out.Errors = append(out.Errors, fmt.Errorf("확인 불가: %s: %v", path, e))
		return out, nil
	}
	defer db.Close()
	old, e := s.File(path)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	var st state
	hasState := e == nil && old.Source == "hermes" && old.Account == a.ID
	if hasState && old.State != "" {
		if e = json.Unmarshal([]byte(old.State), &st); e != nil {
			return out, e
		}
	}
	// 작업 폴더는 sessions.cwd에 있다. 예전 Hermes처럼 없으면 빈 값으로 둔다.
	// sessions에도 model·토큰 같은 이름의 열이 있어 모든 열에 u.를 붙인다.
	cwd, join := `''`, ``
	var n int
	if db.QueryRow(`SELECT count(*) FROM pragma_table_info('sessions') WHERE name IN ('id','cwd')`).Scan(&n) == nil && n == 2 {
		cwd, join = `COALESCE(s.cwd,'')`, ` LEFT JOIN sessions s ON s.id=u.session_id`
	}
	query := `SELECT u.session_id, u.model, u.billing_provider, u.billing_base_url, u.billing_mode, u.task, COALESCE(u.input_tokens,0), COALESCE(u.output_tokens,0), COALESCE(u.cache_read_tokens,0), COALESCE(u.cache_write_tokens,0), COALESCE(u.reasoning_tokens,0), u.last_seen, ` + cwd + ` FROM session_model_usage u` + join
	var rows *sql.Rows
	if hasState {
		rows, e = db.Query(query+` WHERE u.last_seen >= ?`, st.LastSeen-600)
	} else {
		rows, e = db.Query(query)
	}
	if e != nil {
		msg := "확인 불가"
		if strings.Contains(strings.ToLower(e.Error()), "no such column") || strings.Contains(strings.ToLower(e.Error()), "no such table") {
			msg = "확인 불가: 표 구조가 바뀜"
		}
		out.Errors = append(out.Errors, fmt.Errorf("%s: %s: %v", msg, path, e))
		return out, nil
	}
	defer rows.Close()
	tx, e := s.DB.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	for rows.Next() {
		var session, model, provider, base, mode, task, dir string
		var input, output, cached, write, reason int64
		var seen sql.NullFloat64
		if e = rows.Scan(&session, &model, &provider, &base, &mode, &task, &input, &output, &cached, &write, &reason, &seen, &dir); e != nil {
			out.Errors = append(out.Errors, fmt.Errorf("확인 불가: %s: %v", path, e))
			return Result{Errors: out.Errors}, nil
		}
		out.Rows++
		if seen.Valid && (!hasState || seen.Float64 > st.LastSeen) {
			st.LastSeen = seen.Float64
			hasState = true
		}
		if provider == "" {
			provider = "보조"
		}
		key := strings.Join([]string{session, base, mode, task, model}, "|")
		added, err := store.PutUsage(tx, store.Usage{Source: "hermes", Account: a.ID + ":" + provider, Key: key, Model: model, Cwd: dir, TS: int64(seen.Float64), Input: input, CachedInput: cached, CacheWrite: write, Output: output, Reasoning: reason})
		if err != nil {
			return Result{}, err
		}
		if added {
			out.Added++
		}
	}
	if e = rows.Err(); e != nil {
		out.Errors = append(out.Errors, fmt.Errorf("확인 불가: %s: %v", path, e))
		return Result{Errors: out.Errors}, nil
	}
	b, e := json.Marshal(st)
	if e != nil {
		return Result{}, e
	}
	if e = store.PutFile(tx, store.File{Path: path, Source: "hermes", Account: a.ID, Size: info.Size(), MtimeNS: info.ModTime().UnixNano(), State: string(b), UpdatedAt: time.Now().Unix()}); e != nil {
		return Result{}, e
	}
	if e = tx.Commit(); e != nil {
		return Result{}, e
	}
	return out, nil
}
