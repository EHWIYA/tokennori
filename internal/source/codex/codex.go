// 패키지 codex는 Codex 세션 기록을 이어서 읽는다.
package codex

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Result struct {
	Files, Read, Added, Limits, Skipped int
	Errors                              []error
}
type state struct {
	Model      string `json:"model"`
	Creator    string `json:"creator_account_id"`
	HasRecords bool   `json:"has_records"`
	LastTotal  *int64 `json:"last_total,omitempty"`
	// Cwd는 마지막으로 본 작업 폴더다. 이어 읽을 때도 이어서 쓴다.
	Cwd string `json:"cwd,omitempty"`
}
type tokens struct {
	Input     int64 `json:"input_tokens"`
	Cached    int64 `json:"cached_input_tokens"`
	Write     int64 `json:"cache_write_input_tokens"`
	Output    int64 `json:"output_tokens"`
	Reasoning int64 `json:"reasoning_output_tokens"`
	Total     int64 `json:"total_tokens"`
}
type record struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		Model      string  `json:"model"`
		Cwd        string  `json:"cwd"`
		Creator    string  `json:"creator_account_id"`
		ResponseID string  `json:"response_id"`
		Usage      *tokens `json:"usage"`
		Type       string  `json:"type"`
		Info       *struct {
			Total *tokens `json:"total_token_usage"`
			Last  *tokens `json:"last_token_usage"`
		} `json:"info"`
		Rate *struct {
			ID        string  `json:"limit_id"`
			Plan      string  `json:"plan_type"`
			Primary   *window `json:"primary"`
			Secondary *window `json:"secondary"`
		} `json:"rate_limits"`
	} `json:"payload"`
}
type window struct {
	Used    float64 `json:"used_percent"`
	Minutes int64   `json:"window_minutes"`
	Resets  int64   `json:"resets_at"`
}

func Collect(s *store.Store, a config.Account) (Result, error) {
	var out Result
	root := filepath.Join(a.Home, "sessions")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			out.Errors = append(out.Errors, fmt.Errorf("%s: %w", path, e))
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		out.Files++
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		r, e := readFile(s, a, path, filepath.ToSlash(rel))
		if e != nil {
			if errors.Is(e, errFile) {
				out.Errors = append(out.Errors, e)
				return nil
			}
			return e
		}
		out.Read += r.Read
		out.Added += r.Added
		out.Limits += r.Limits
		out.Skipped += r.Skipped
		return nil
	})
	return out, err
}

var errFile = errors.New("파일 읽기 실패")

func readFile(s *store.Store, a config.Account, path, rel string) (Result, error) {
	var result Result
	info, e := os.Stat(path)
	if e != nil {
		return result, fmt.Errorf("%w: %s: %v", errFile, path, e)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return result, fmt.Errorf("%w: 파일 정보 없음", errFile)
	}
	inode := int64(stat.Ino)
	old, e := s.File(path)
	if e != nil && e != sql.ErrNoRows {
		return result, e
	}
	same := e == nil && old.Inode == inode && old.Account == a.ID && old.Source == "codex"
	if same && old.Size == info.Size() && old.MtimeNS == info.ModTime().UnixNano() && old.Offset == info.Size() {
		return result, nil
	}
	var st state
	var offset int64
	if same && info.Size() >= old.Offset {
		offset = old.Offset
		if old.State != "" {
			if e = json.Unmarshal([]byte(old.State), &st); e != nil {
				return result, e
			}
		}
	}
	f, e := os.Open(path)
	if e != nil {
		return result, fmt.Errorf("%w: %s: %v", errFile, path, e)
	}
	defer f.Close()
	if _, e = f.Seek(offset, io.SeekStart); e != nil {
		return result, fmt.Errorf("%w: %s: %v", errFile, path, e)
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	result.Read = 1
	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		line, n, complete, relevant, tooBig, err := nextLine(reader)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %s: %v", errFile, path, err)
		}
		if !complete {
			break
		}
		offset += n
		if !relevant {
			continue // 대상이 아닌 줄(대화 내용 등)은 세지 않는다.
		}
		if tooBig {
			result.Skipped++
			continue
		}
		var rec record
		if json.Unmarshal(line, &rec) != nil {
			result.Skipped++
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
		if err != nil {
			result.Skipped++
			continue
		}
		ts := t.Unix()
		p := rec.Payload
		switch rec.Type {
		case "session_meta":
			st.Creator = p.Creator
			if p.Cwd != "" {
				st.Cwd = p.Cwd
			}
		case "turn_context":
			st.Model = p.Model
			if p.Cwd != "" {
				st.Cwd = p.Cwd
			}
		case "token_usage_record":
			st.HasRecords = true
			if p.ResponseID == "" || p.Usage == nil {
				result.Skipped++
				continue
			}
			added, err := putUsage(tx, a.ID, "resp:"+p.ResponseID, st.Model, st.Cwd, ts, *p.Usage)
			if err != nil {
				return Result{}, err
			}
			if added {
				result.Added++
			}
		case "event_msg":
			if p.Type != "token_count" {
				continue
			}
			if p.Rate != nil {
				id := p.Rate.ID
				if id == "" {
					id = "codex"
				}
				for _, w := range []struct {
					name string
					val  *window
				}{{"primary", p.Rate.Primary}, {"secondary", p.Rate.Secondary}} {
					if w.val == nil {
						continue
					}
					updated, err := store.PutLimit(tx, store.Limit{Source: "codex", Account: a.ID, ID: id, Window: w.name, Minutes: w.val.Minutes, Used: w.val.Used, ResetsAt: w.val.Resets, Plan: p.Rate.Plan, ObservedAt: ts})
					if err != nil {
						return Result{}, err
					}
					if updated {
						result.Limits++
					}
				}
			}
			if !st.HasRecords && p.Info != nil && p.Info.Total != nil && p.Info.Last != nil {
				total := p.Info.Total.Total
				if st.LastTotal == nil || *st.LastTotal != total {
					added, err := putUsage(tx, a.ID, fmt.Sprintf("tc:%s:%d", rel, total), st.Model, st.Cwd, ts, *p.Info.Last)
					if err != nil {
						return Result{}, err
					}
					if added {
						result.Added++
					}
					st.LastTotal = &total
				}
			}
		default:
			result.Skipped++
		}
	}
	b, e := json.Marshal(st)
	if e != nil {
		return Result{}, e
	}
	e = store.PutFile(tx, store.File{Path: path, Source: "codex", Account: a.ID, Inode: inode, Size: info.Size(), MtimeNS: info.ModTime().UnixNano(), Offset: offset, State: string(b), UpdatedAt: time.Now().Unix()})
	if e != nil {
		return Result{}, e
	}
	if e = tx.Commit(); e != nil {
		return Result{}, e
	}
	return result, nil
}
func putUsage(tx *sql.Tx, account, key, model, cwd string, ts int64, t tokens) (bool, error) {
	if model == "" {
		model = "알 수 없음"
	}
	// Codex의 input_tokens는 캐시 읽기분을 포함한다. 저장소 기준(캐시 제외 새 입력)으로 바꾼다.
	input := t.Input - t.Cached
	if input < 0 {
		input = 0
	}
	return store.PutUsage(tx, store.Usage{Source: "codex", Account: account, Key: key, Model: model, Cwd: cwd, TS: ts, Input: input, CachedInput: t.Cached, CacheWrite: t.Write, Output: t.Output, Reasoning: t.Reasoning})
}

// 앞부분만 살펴 대상이 아닌 긴 줄을 메모리에 쌓지 않는다.
func nextLine(r *bufio.Reader) (line []byte, n int64, complete, relevant, tooBig bool, err error) {
	first := true
	for {
		part, e := r.ReadSlice('\n')
		n += int64(len(part))
		if first {
			prefix := part
			if len(prefix) > 512 {
				prefix = prefix[:512]
			}
			relevant = bytes.Contains(prefix, []byte(`"type":"token_usage_record"`)) || bytes.Contains(prefix, []byte(`"type":"turn_context"`)) || bytes.Contains(prefix, []byte(`"type":"session_meta"`)) || bytes.Contains(prefix, []byte(`"type":"event_msg","payload":{"type":"token_count"`))
			first = false
		}
		if relevant && !tooBig {
			if len(line)+len(part) > 8*1024*1024 {
				line = nil
				tooBig = true
			} else {
				line = append(line, part...)
			}
		}
		if e == nil {
			return line, n, true, relevant, tooBig, nil
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		if e == io.EOF {
			return nil, n, false, relevant, tooBig, nil
		}
		return nil, n, false, relevant, tooBig, e
	}
}
