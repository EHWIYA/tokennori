package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/store"
)

func TestNumber(t *testing.T) {
	for _, v := range []struct {
		n    int64
		raw  bool
		want string
	}{{0, false, "0"}, {9999, false, "9,999"}, {10000, false, "1.0만"}, {123456, false, "12.3만"}, {123456789, false, "1.23억"}, {123456789, true, "123,456,789"}} {
		if got := number(v.n, v.raw); got != v.want {
			t.Errorf("number(%d,%v)=%s", v.n, v.raw, got)
		}
	}
}
func TestStatus(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"timezone":"Asia/Seoul","skip_auto_discovery":true,"codex":[{"home":"codex-a","name":"계정 A"}],"hermes":[{"home":"hermes-a","name":"계정 H","providers":{"provider":"계정 A"}}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	now, _ := time.Parse(time.RFC3339, "2026-11-24T16:40:00+09:00")
	for i, u := range []store.Usage{{Source: "codex", Account: "codex-a", Model: "today", TS: now.Unix(), Input: 123456}, {Source: "codex", Account: "codex-a", Model: "yesterday", TS: now.AddDate(0, 0, -1).Truncate(24 * time.Hour).Unix()}, {Source: "codex", Account: "codex-a", Model: "old", TS: now.AddDate(0, 0, -8).Unix()}, {Source: "hermes", Account: "hermes-a:provider", Model: "h", TS: now.Unix()}, {Source: "claude", Account: "c", Model: "c", TS: now.Unix()}} {
		if i == 1 {
			u.TS = time.Date(2026, 11, 23, 23, 59, 0, 0, now.Location()).Unix()
		}
		u.Key = fmt.Sprint(i)
		if _, err = store.PutUsage(tx, u); err != nil {
			t.Fatal(err)
		}
	}
	for _, l := range []store.Limit{{Source: "codex", Account: "codex-a", ID: "codex", Window: "weekly", Minutes: 10080, Used: 10.6, ResetsAt: now.Add(41 * time.Hour).Unix(), ObservedAt: now.Add(-13 * time.Minute).Unix()}, {Source: "codex", Account: "b", ID: "codex", Window: "weekly", Minutes: 10080, Used: 20, ResetsAt: now.Add(-time.Hour).Unix(), ObservedAt: now.Add(-25 * time.Hour).Unix()}} {
		if _, err = store.PutLimit(tx, l); err != nil {
			t.Fatal(err)
		}
	}
	if err = store.PutFile(tx, store.File{Path: "fake", UpdatedAt: now.Add(-time.Minute).Unix()}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var out, errout bytes.Buffer
	code := run([]string{"status", "--home", dir, "--config", cfg, "--db", path, "--now", now.Format(time.RFC3339)}, &out, &errout)
	if code != 0 {
		t.Fatalf("code %d: %s", code, errout.String())
	}
	text := out.String()
	for _, want := range []string{"주간", "11%", "1일 17시간 뒤", "초기화됨 — 새 값 대기", "⚠ 오래됨", "계정 A", "도구", "CLI", "계정 H", "Claude Code", "확인 불가 (MVP 3에서 추가)", "12.3만", "마지막 수집: 11-24 16:39 (1분 전)"} {
		if !strings.Contains(text, want) {
			t.Errorf("없음 %q:\n%s", want, text)
		}
	}
	parts := strings.Split(text, "[토큰] 최근 7일")
	if len(parts) != 2 || strings.Contains(parts[0], "yesterday") || !strings.Contains(parts[1], "yesterday") || strings.Contains(text, "old") {
		t.Errorf("기간 오류: %s", text)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Error("DB 변경됨")
	}
	// 수집 중 미완료 쓰기가 있어도 잠금을 기다리지 않고 마지막 확정 값을 읽는다.
	writer, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := writer.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.PutUsage(pending, store.Usage{Source: "codex", Account: "codex-a", Key: "pending", Model: "pending", TS: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errout.Reset()
	if code := run([]string{"status", "--home", dir, "--config", cfg, "--db", path, "--now", now.Format(time.RFC3339)}, &out, &errout); code != 0 || strings.Contains(out.String(), "pending") {
		t.Fatalf("수집 중 읽기 실패: %d %s", code, errout.String())
	}
	if err = pending.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}

}
func TestStatusErrors(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		args []string
		want string
	}{{[]string{"--db", filepath.Join(dir, "missing")}, "아직 수집 기록이 없습니다"}, {[]string{"--tz", "Invalid/Zone"}, "시간대 오류"}} {
		var out, errout bytes.Buffer
		args := append([]string{"status", "--home", dir, "--config", filepath.Join(dir, "missing-config")}, tc.args...)
		if code := run(args, &out, &errout); code != 1 || !strings.Contains(errout.String(), tc.want) {
			t.Errorf("code %d: %s", code, errout.String())
		}
	}
}
