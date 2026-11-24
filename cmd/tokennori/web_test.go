package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWebCommands(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "config.json")
	db := filepath.Join(root, "test.db")
	if err := os.WriteFile(cfg, []byte(`{"skip_auto_discovery":true,"timezone":"Asia/Seoul"}`), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--home", root, "--config", cfg, "--db", db}
	var out, errs bytes.Buffer
	if code := run(append([]string{"collect"}, args...), &out, &errs); code != 0 {
		t.Fatalf("collect: %s", errs.String())
	}
	if _, err := os.Stat(filepath.Join(root, "data.json")); !os.IsNotExist(err) {
		t.Fatal("지정하지 않은 파일 생성")
	}
	for _, command := range []string{"collect", "web"} {
		target := filepath.Join(root, command)
		out.Reset()
		errs.Reset()
		a := append([]string{command}, args...)
		a = append(a, "--web-dir", target)
		if code := run(a, &out, &errs); code != 0 {
			t.Fatalf("%s: %s", command, errs.String())
		}
		for _, name := range []string{"index.html", "data.json"} {
			if _, err := os.Stat(filepath.Join(target, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
}
