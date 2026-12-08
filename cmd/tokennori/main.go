// tokennori 명령행 진입점.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/EHWIYA/tokennori/internal/cloud"
	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/lock"
	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/source/claude"
	"github.com/EHWIYA/tokennori/internal/source/codex"
	"github.com/EHWIYA/tokennori/internal/source/hermes"
	"github.com/EHWIYA/tokennori/internal/source/official"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/version"
	"github.com/EHWIYA/tokennori/internal/web"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"
	_ "time/tzdata"
)

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintf(stdout, "tokennori %s\n", version.Version)
		return 0
	}
	if len(args) == 0 {
		fmt.Fprintln(stdout, "사용법: tokennori [--version] | collect [옵션] | status [옵션] | web [옵션] | push-serve [옵션] | demo [옵션]")
		return 0
	}
	if args[0] == "demo" {
		return runDemo(args[1:], stdout, stderr)
	}
	if args[0] == "web" {
		return runWeb(args[1:], stderr)
	}
	if args[0] == "push-serve" {
		return runPushServe(args[1:], stderr)
	}
	if args[0] == "status" {
		return runStatus(args[1:], stdout, stderr)
	}
	if args[0] != "collect" {
		fmt.Fprintln(stderr, "알 수 없는 명령:", args[0])
		return 2
	}
	fs := flag.NewFlagSet("collect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	homeFlag, configFlag, dbFlag, e := commonFlags(fs)
	if e != nil {
		fmt.Fprintln(stderr, e)
		return 1
	}
	webDir := fs.String("web-dir", "", "웹 파일 폴더")
	forceLimits := fs.Bool("force-limits", false, "공식 한도 강제 조회")
	quiet := fs.Bool("quiet", false, "오류만 출력")
	if e = fs.Parse(args[1:]); e != nil {
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "알 수 없는 인자:", fs.Arg(0))
		return 1
	}
	c, e := config.Load(*configFlag, *homeFlag)
	if e != nil {
		fmt.Fprintln(stderr, e)
		return 1
	}
	if e = os.MkdirAll(filepath.Dir(*dbFlag), 0700); e != nil {
		fmt.Fprintln(stderr, e)
		return 1
	}
	l, e := lock.Acquire(filepath.Join(filepath.Dir(*dbFlag), "tokennori.lock"))
	if errors.Is(e, lock.ErrLocked) {
		if !*quiet {
			fmt.Fprintln(stdout, e)
		}
		return 0
	}
	if e != nil {
		fmt.Fprintln(stderr, e)
		return 1
	}
	defer l.Close()
	s, e := store.Open(*dbFlag)
	if e != nil {
		fmt.Fprintln(stderr, e)
		return 1
	}
	defer s.Close()
	start := time.Now()
	total := codex.Result{}
	for _, a := range c.Codex {
		begin := time.Now()
		r, err := codex.Collect(s, a)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		for _, x := range r.Errors {
			fmt.Fprintln(stderr, x)
		}
		total.Files += r.Files
		total.Read += r.Read
		total.Added += r.Added
		total.Limits += r.Limits
		total.Skipped += r.Skipped
		if !*quiet {
			fmt.Fprintf(stdout, "codex  %s (%s): 파일 %d개 중 새로 읽음 %d개, 응답 %d건 추가, 한도 %d건 갱신, 건너뛴 줄 %d — %.2f초\n", a.Name, a.ID, r.Files, r.Read, r.Added, r.Limits, r.Skipped, time.Since(begin).Seconds())
		}
	}
	for _, a := range c.Claude {
		begin := time.Now()
		r, err := claude.Collect(s, a)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		for _, x := range r.Errors {
			fmt.Fprintln(stderr, x)
		}
		total.Files += r.Files
		total.Read += r.Read
		total.Added += r.Added
		total.Skipped += r.Skipped
		if !*quiet {
			fmt.Fprintf(stdout, "claude %s (%s): 파일 %d개 중 새로 읽음 %d개, 응답 %d건 추가, 건너뛴 줄 %d — %.2f초\n", a.Name, a.ID, r.Files, r.Read, r.Added, r.Skipped, time.Since(begin).Seconds())
		}
	}
	for _, a := range c.Hermes {
		begin := time.Now()
		r, err := hermes.Collect(s, a)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		for _, x := range r.Errors {
			fmt.Fprintln(stderr, x)
		}
		total.Added += r.Added
		if !*quiet {
			fmt.Fprintf(stdout, "hermes %s (%s): 행 %d개 읽음, %d건 추가 — %.2f초\n", a.Name, a.ID, r.Rows, r.Added, time.Since(begin).Seconds())
		}
	}
	if c.LimitsEnabled() {
		for _, group := range []struct {
			source   string
			accounts []config.Account
		}{{"codex", c.Codex}, {"claude", c.Claude}} {
			for _, a := range group.accounts {
				begin := time.Now()
				r, err := (official.Client{}).Collect(s, group.source, a, *forceLimits)
				if err != nil {
					fmt.Fprintln(stderr, "한도 저장 실패:", err)
					continue
				}
				line := ""
				if r.Skipped {
					line = "건너뜀(4분 안에 조회함)"
				} else if r.Message != "" {
					line = "확인 불가 — " + r.Message
				} else {
					line = fmt.Sprintf("공식 값 %d건 갱신 — %.2f초", r.Count, time.Since(begin).Seconds())
				}
				if !*quiet {
					fmt.Fprintf(stdout, "한도  %s (%s): %s\n", a.Name, a.ID, line)
				} else if r.Message != "" {
					fmt.Fprintf(stderr, "한도  %s (%s): %s\n", a.Name, a.ID, line)
				}
			}
		}
	}
	// 한도 기록은 35일만 둔다(주간 그래프는 이번·지난 2주만 쓴다).
	if e = s.PruneHistory(time.Now().AddDate(0, 0, -35).Unix()); e != nil {
		fmt.Fprintln(stderr, "한도 기록 정리:", e)
		return 1
	}
	// 새 기록이 없어도 수집이 돌았다는 것을 status가 알 수 있게 남긴다.
	if e = s.SetMeta("last_collect", strconv.FormatInt(time.Now().Unix(), 10)); e != nil {
		fmt.Fprintln(stderr, e)
		return 1
	}
	dir := c.WebDir
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "web-dir" {
			dir = *webDir
		}
	})
	now := time.Now()
	var sender *push.Sender
	if c.Push {
		k, err := push.LoadOrCreateKey(pushKeyPath(*dbFlag))
		if err != nil {
			fmt.Fprintln(stderr, "알림 키:", err)
		} else {
			c.PushKey = push.PublicKey(k)
			sender = &push.Sender{Key: k}
		}
	}
	var data web.Data
	if dir != "" {
		if data, e = web.WriteData(s.DB, c, config.ExpandHome(dir, *homeFlag), now); e != nil {
			fmt.Fprintln(stderr, "웹 파일 쓰기:", e)
			return 1
		}
	} else if sender != nil {
		if data, e = web.Build(s.DB, c, now); e != nil {
			fmt.Fprintln(stderr, "알림 판단:", e)
			return 1
		}
	}
	if sender != nil {
		notify(s, *sender, data, c, now, stderr)
	}
	cloudURL := c.CloudSnapshotURL
	if endpoint := os.Getenv("TOKENNORI_CLOUD_SNAPSHOT_URL"); endpoint != "" {
		cloudURL = endpoint
	}
	if cloudURL != "" {
		p := cloud.Publisher{URL: cloudURL, Token: cloudCredential("writer", "TOKENNORI_CLOUD_WRITE_TOKEN")}
		key := cloudCredential("pseudonym", "TOKENNORI_CLOUD_PSEUDONYM_KEY")
		if !p.Valid() || len(key) < 32 || key == p.Token {
			fmt.Fprintln(stderr, cloud.ErrConfig)
		} else if payload, err := web.BuildCloud(s.DB, c, now, key); err != nil {
			fmt.Fprintln(stderr, err) // 고정 문구만 반환한다.
		} else if err := p.Send(context.Background(), payload); err != nil {
			fmt.Fprintln(stderr, err)
		}
	}
	if !*quiet {
		fmt.Fprintf(stdout, "합계: 파일 %d개, 새로 읽음 %d개, 응답 %d건 추가, 한도 %d건 갱신, 건너뛴 줄 %d — %.2f초\n", total.Files, total.Read, total.Added, total.Limits, total.Skipped, time.Since(start).Seconds())
	}
	return 0
}
func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
