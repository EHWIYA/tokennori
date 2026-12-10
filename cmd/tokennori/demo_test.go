package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/demo"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
)

func TestDemo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	var out, errs bytes.Buffer
	if code := run([]string{"demo", "--web-dir", dir, "--config", filepath.Join(home, "missing"), "--db", filepath.Join(home, "missing.db")}, &out, &errs); code != 0 {
		t.Fatalf("종료 %d: %s", code, errs.String())
	}
	for _, s := range []string{"계정 A", "계정 B", "계정 C", "5시간", "주간", "화면 보기:"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("출력에 %q 없음", s)
		}
	}
	for _, name := range []string{"index.html", "data.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Accounts []json.RawMessage `json:"accounts"`
	}
	if err = json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Accounts) < 3 {
		t.Fatalf("계정 수: %d", len(data.Accounts))
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("홈 변경: %v %v", entries, err)
	}
}

func TestDemoStatic(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	var out, errs bytes.Buffer
	if code := run([]string{"demo", "--static", "--web-dir", dir}, &out, &errs); code != 0 {
		t.Fatalf("종료 %d: %s", code, errs.String())
	}
	page, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil || !bytes.Contains(page, []byte(`<html lang="ko" data-demo>`)) {
		t.Fatalf("데모 표시 없음: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sw.js")); !os.IsNotExist(err) {
		t.Fatalf("정적 데모에 서비스 워커가 남음: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "data.json"))
	if err != nil || bytes.Contains(data, []byte("push_key")) {
		t.Fatalf("정적 데모 데이터: %v", err)
	}
}

func TestDemoFixture(t *testing.T) {
	now, err := time.Parse(time.RFC3339, "2026-01-15T09:00:00+09:00")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	s, err := store.Open(filepath.Join(root, "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = demo.Seed(s, now); err != nil {
		t.Fatal(err)
	}
	if err = web.Write(s.DB, demo.Config(), root, now); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		Accounts []struct {
			Limits []struct {
				Minutes int64 `json:"window_minutes"`
				Closed  []struct {
					Remaining *float64 `json:"remaining"`
				} `json:"closed"`
			} `json:"limits"`
		} `json:"accounts"`
	}
	if err = json.Unmarshal(got, &sample); err != nil {
		t.Fatal(err)
	}
	for _, a := range sample.Accounts {
		for _, l := range a.Limits {
			if l.Minutes == 10080 && (len(l.Closed) != 4 || l.Closed[2].Remaining != nil || l.Closed[0].Remaining == nil || *l.Closed[0].Remaining != 42) {
				t.Fatal("최근 4주 공식 관측과 누락 예시가 다릅니다")
			}
		}
	}
	fixture := filepath.Join("..", "..", "testdata", "web", "data.json")
	if os.Getenv("TOKENNORI_UPDATE_DEMO_FIXTURE") == "1" {
		if err = os.WriteFile(fixture, got, 0644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("데모 결과와 샘플이 다릅니다")
	}
}
