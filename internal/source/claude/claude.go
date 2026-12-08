// 패키지 claude는 Claude Code 기록을 이어서 읽는다.
package claude

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/store"
)

type Result struct {
	Files, Read, Added, Skipped int
	Errors                      []error
}

var errFile = errors.New("파일 읽기 실패")

type record struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Request   string `json:"requestId"`
	Cwd       string `json:"cwd"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			Input   int64 `json:"input_tokens"`
			Cached  int64 `json:"cache_read_input_tokens"`
			Write   int64 `json:"cache_creation_input_tokens"`
			Output  int64 `json:"output_tokens"`
			Details struct {
				Thinking int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
	} `json:"message"`
}

func Collect(s *store.Store, a config.Account) (Result, error) {
	var out Result
	err := filepath.WalkDir(filepath.Join(a.Home, "projects"), func(path string, d os.DirEntry, e error) error {
		if e != nil {
			out.Errors = append(out.Errors, fmt.Errorf("확인 불가: %s: %w", path, e))
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		out.Files++
		r, e := readFile(s, a, path)
		if e != nil {
			if errors.Is(e, errFile) {
				out.Errors = append(out.Errors, e)
				return nil
			}
			return e
		}
		out.Read += r.Read
		out.Added += r.Added
		out.Skipped += r.Skipped
		return nil
	})
	return out, err
}
func readFile(s *store.Store, a config.Account, path string) (Result, error) {
	var r Result
	info, e := os.Stat(path)
	if e != nil {
		return r, fmt.Errorf("%w: %s: %v", errFile, path, e)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return r, fmt.Errorf("%w: 파일 정보 없음", errFile)
	}
	old, e := s.File(path)
	if e != nil && e != sql.ErrNoRows {
		return r, e
	}
	same := e == nil && old.Inode == int64(stat.Ino) && old.Account == a.ID && old.Source == "claude"
	if same && old.Size == info.Size() && old.MtimeNS == info.ModTime().UnixNano() && old.Offset == info.Size() {
		return r, nil
	}
	var offset int64
	if same && info.Size() >= old.Offset && info.Size() >= old.Size {
		offset = old.Offset
	}
	f, e := os.Open(path)
	if e != nil {
		return r, fmt.Errorf("%w: %s: %v", errFile, path, e)
	}
	defer f.Close()
	if _, e = f.Seek(offset, io.SeekStart); e != nil {
		return r, fmt.Errorf("%w: %s: %v", errFile, path, e)
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return r, e
	}
	defer tx.Rollback()
	r.Read = 1
	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		line, n, complete, large, err := nextLine(reader)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %s: %v", errFile, path, err)
		}
		if !complete {
			break
		}
		offset += n
		if large {
			r.Skipped++
			continue
		}
		if !bytes.Contains(line, []byte(`"type":"assistant"`)) || !bytes.Contains(line, []byte(`"usage"`)) {
			continue
		}
		var rec record
		if json.Unmarshal(line, &rec) != nil {
			r.Skipped++
			continue
		}
		if rec.Type != "assistant" || rec.Message.Usage == nil || rec.Message.Model == "<synthetic>" {
			continue
		}
		key := "msg:" + rec.Message.ID
		if rec.Message.ID == "" {
			if rec.Request == "" {
				r.Skipped++
				continue
			}
			key = "req:" + rec.Request
		}
		t, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
		if err != nil {
			r.Skipped++
			continue
		}
		u := rec.Message.Usage
		added, err := store.PutUsage(tx, store.Usage{Source: "claude", Account: a.ID, Key: key, Model: rec.Message.Model, Cwd: rec.Cwd, TS: t.Unix(), Input: u.Input, CachedInput: u.Cached, CacheWrite: u.Write, Output: u.Output, Reasoning: u.Details.Thinking})
		if err != nil {
			return Result{}, err
		}
		if added {
			r.Added++
		}
	}
	if e = store.PutFile(tx, store.File{Path: path, Source: "claude", Account: a.ID, Inode: int64(stat.Ino), Size: info.Size(), MtimeNS: info.ModTime().UnixNano(), Offset: offset, UpdatedAt: time.Now().Unix()}); e != nil {
		return Result{}, e
	}
	if e = tx.Commit(); e != nil {
		return Result{}, e
	}
	return r, nil
}
func nextLine(r *bufio.Reader) (line []byte, n int64, complete, large bool, err error) {
	for {
		p, e := r.ReadSlice('\n')
		n += int64(len(p))
		if !large {
			if len(line)+len(p) > 32*1024*1024 {
				line = nil
				large = true
			} else {
				line = append(line, p...)
			}
		}
		if e == nil {
			return line, n, true, large, nil
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		if e == io.EOF {
			return nil, n, false, large, nil
		}
		return nil, n, false, large, e
	}
}
