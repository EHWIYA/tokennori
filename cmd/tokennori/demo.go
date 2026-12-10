package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/EHWIYA/tokennori/internal/demo"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
)

func runDemo(args []string, out, errout io.Writer) int {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(errout)
	dir := fs.String("web-dir", "", "웹 파일 폴더")
	static := fs.Bool("static", false, "공개 정적 데모: 고정 데이터, 새로 고침·알림·설치 끔")
	tz := fs.String("tz", "Asia/Seoul", "시간대")
	// 공통 옵션은 실제 설정이나 DB에 접근하지 않고 무시한다.
	fs.String("config", "", "무시하는 설정 파일")
	fs.String("db", "", "무시하는 DB")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(errout, "알 수 없는 인자:", fs.Arg(0))
		return 1
	}
	loc, err := time.LoadLocation(*tz)
	if err != nil {
		fmt.Fprintln(errout, "시간대:", err)
		return 1
	}
	tmp, err := os.MkdirTemp("", "tokennori-demo-")
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	defer os.RemoveAll(tmp)
	s, err := store.Open(filepath.Join(tmp, "demo.db"))
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	defer s.Close()
	now := time.Now().In(loc)
	c := demo.Config()
	c.Timezone = *tz
	if err = demo.Seed(s, now); err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	tx, err := s.DB.Begin()
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	err = writeStatus(tx, out, c, now, false)
	tx.Rollback()
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	if *dir != "" {
		if err = web.Write(s.DB, c, *dir, now); err != nil {
			fmt.Fprintln(errout, err)
			return 1
		}
		if *static {
			if err = makeStatic(*dir); err != nil {
				fmt.Fprintln(errout, err)
				return 1
			}
		}
		fmt.Fprintf(out, "화면 보기: %s에서 python3 -m http.server 8000 → http://localhost:8000\n", *dir)
	}
	return 0
}

// makeStatic turns a demo web folder into a fixed public sample: the page is marked as
// demo mode and the service worker is removed so nothing polls, installs or subscribes.
func makeStatic(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "data.json"))
	if err != nil {
		return err
	}
	if bytes.Contains(data, []byte(`"push_key"`)) {
		return errors.New("정적 데모에 알림 키가 들어 있어요")
	}
	path := filepath.Join(dir, "index.html")
	page, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	marked := bytes.Replace(page, []byte(`<html lang="ko">`), []byte(`<html lang="ko" data-demo>`), 1)
	if bytes.Equal(marked, page) {
		return errors.New("데모 표시를 넣을 수 없어요")
	}
	if err = os.WriteFile(path, marked, 0o644); err != nil {
		return err
	}
	if err = os.Remove(filepath.Join(dir, "sw.js")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
