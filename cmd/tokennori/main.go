// tokennori 명령행 진입점. 수집(collect)·표시(status)는 MVP 1에서 추가한다.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/EHWIYA/tokennori/internal/version"
)

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tokennori", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "버전 출력")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "사용법: tokennori [--version]")
		fmt.Fprintln(stderr, "AI 구독 계정 사용량·한도 보기")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintf(stdout, "tokennori %s\n", version.Version)
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
