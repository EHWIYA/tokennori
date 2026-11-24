package main

import (
	"bytes"
	"fmt"
	"testing"
)

func TestTableAlignsKoreanAndNumbers(t *testing.T) {
	var b bytes.Buffer
	w := newTable(&b)
	fmt.Fprintln(w, "출처\t계정\t출력")
	fmt.Fprintln(w, "codex\t계정 A\t12.3만")
	fmt.Fprintln(w, "claude\tB\t354")
	fmt.Fprintln(w, "claude\t계정 C\t확인 불가")
	fmt.Fprintln(w, "hermes\t안내 문구는 열 너비에 넣지 않는다")
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSuffix(b.Bytes(), []byte("\n")), []byte("\n"))
	if len(lines) != 5 {
		t.Fatalf("줄 수 %d\n%s", len(lines), b.String())
	}
	// 계정 열 시작 위치(표시 폭)가 모든 줄에서 같아야 한다.
	col := func(line string) int { return displayWidth(line[:len(line)-len(trimFirst(line))]) }
	first := col(string(lines[0]))
	for _, l := range lines[1:] {
		if c := col(string(l)); c != first {
			t.Fatalf("열 어긋남 %d != %d\n%s", c, first, b.String())
		}
	}
}

// trimFirst는 첫 칸과 뒤따르는 공백을 뺀 나머지를 돌려준다.
func trimFirst(line string) string {
	i := bytes.IndexByte([]byte(line), ' ')
	for i < len(line) && line[i] == ' ' {
		i++
	}
	return line[i:]
}

func TestDisplayWidth(t *testing.T) {
	for s, want := range map[string]int{"abc": 3, "한글": 4, "계정 A": 6, "⚠": 1, "12.3만": 6} {
		if got := displayWidth(s); got != want {
			t.Fatalf("%q: %d != %d", s, got, want)
		}
	}
}
