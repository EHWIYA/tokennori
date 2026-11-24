package main

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// table은 탭으로 나눈 줄을 받아 열을 맞춰 출력한다.
// text/tabwriter는 한글을 1칸으로 세어 열이 어긋나므로, 터미널 표시 폭(한글·한자 2칸)으로 맞춘다.
// 숫자 열은 오른쪽 정렬한다. 열 수가 모자란 줄의 마지막 칸(예: "확인 불가" 안내)은 열 너비 계산에서 뺀다.
type table struct {
	out io.Writer
	buf bytes.Buffer
}

func newTable(out io.Writer) *table { return &table{out: out} }

func (t *table) Write(p []byte) (int, error) { return t.buf.Write(p) }

var numericCell = regexp.MustCompile(`^(-|[0-9][0-9.,]*(만|억|%)?)$`)

func (t *table) Flush() error {
	text := strings.TrimSuffix(t.buf.String(), "\n")
	t.buf.Reset()
	if text == "" {
		return nil
	}
	var rows [][]string
	cols := 0
	for _, line := range strings.Split(text, "\n") {
		cells := strings.Split(line, "\t")
		rows = append(rows, cells)
		if len(cells) > cols {
			cols = len(cells)
		}
	}
	widths := make([]int, cols)
	numeric := make([]bool, cols)
	for i := range numeric {
		numeric[i] = true
	}
	seen := make([]bool, cols)
	for r, cells := range rows {
		for i, c := range cells {
			if len(cells) < cols && i == len(cells)-1 {
				continue // 안내 문구는 열 너비에 넣지 않는다.
			}
			if w := displayWidth(c); w > widths[i] {
				widths[i] = w
			}
			if r > 0 && c != "" {
				seen[i] = true
				if !numericCell.MatchString(c) {
					numeric[i] = false
				}
			}
		}
	}
	var b strings.Builder
	for _, cells := range rows {
		var line strings.Builder
		for i, c := range cells {
			last := i == len(cells)-1
			if len(cells) < cols && last {
				line.WriteString(c)
				break
			}
			pad := strings.Repeat(" ", widths[i]-displayWidth(c))
			if numeric[i] && seen[i] {
				line.WriteString(pad + c)
			} else if last {
				line.WriteString(c)
			} else {
				line.WriteString(c + pad)
			}
			if !last {
				line.WriteString("  ")
			}
		}
		b.WriteString(strings.TrimRight(line.String(), " ") + "\n")
	}
	_, err := io.WriteString(t.out, b.String())
	return err
}

// displayWidth는 터미널에서 차지하는 칸 수다(한글·한자·전각 2칸, 나머지 1칸).
func displayWidth(s string) int {
	n := 0
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		switch {
		case r >= 0x1100 && r <= 0x115F, r >= 0x2E80 && r <= 0xA4CF, r >= 0xAC00 && r <= 0xD7A3,
			r >= 0xF900 && r <= 0xFAFF, r >= 0xFE30 && r <= 0xFE4F, r >= 0xFF00 && r <= 0xFF60, r >= 0xFFE0 && r <= 0xFFE6:
			n += 2
		default:
			n++
		}
	}
	return n
}
