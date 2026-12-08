package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/web"
)

func runWeb(args []string, errout io.Writer) int {
	fs := flag.NewFlagSet("web", flag.ContinueOnError)
	fs.SetOutput(errout)
	home, cfg, path, err := commonFlags(fs)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	dir := fs.String("web-dir", "", "웹 파일 폴더")
	if err = fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(errout, "알 수 없는 인자:", fs.Arg(0))
		return 1
	}
	c, err := config.Load(*cfg, *home)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	target := c.WebDir
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "web-dir" {
			target = *dir
		}
	})
	if target == "" {
		fmt.Fprintln(errout, "웹 폴더를 지정하세요.")
		return 1
	}
	if _, err = os.Stat(*path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(errout, "수집 기록이 없습니다.")
		} else {
			fmt.Fprintln(errout, err)
		}
		return 1
	}
	absolute, err := filepath.Abs(*path)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	dsn := (&url.URL{Scheme: "file", Path: absolute, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	defer db.Close()
	// 알림을 켰으면 공개 키를 화면에 넣는다(키는 수집이 만든다, 여기서는 읽기만).
	if c.Push {
		if k, _ := push.LoadKey(pushKeyPath(*path)); k != nil {
			c.PushKey = push.PublicKey(k)
		}
	}
	if err = web.Write(db, c, config.ExpandHome(target, *home), time.Now()); err != nil {
		fmt.Fprintln(errout, "웹 파일 쓰기:", err)
		return 1
	}
	return 0
}
