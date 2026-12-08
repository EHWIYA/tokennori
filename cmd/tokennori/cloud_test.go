package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectKeepsNASOutputWhenCloudUnavailable(t *testing.T) {
	root := t.TempDir()
	for _, opt := range []bool{false, true} {
		name := "disabled"
		cloud := ""
		if opt {
			name = "enabled"
			cloud = `,"cloud_snapshot_url":"https://invalid.example/api/snapshot"`
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("TOKENNORI_CLOUD_WRITE_TOKEN", "")
			t.Setenv("TOKENNORI_CLOUD_PSEUDONYM_KEY", "")
			cfg := filepath.Join(root, name+".json")
			if err := os.WriteFile(cfg, []byte(`{"timezone":"UTC","official_limits":false,"skip_auto_discovery":true`+cloud+`}`), 0600); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(root, name)
			var out, errs bytes.Buffer
			if code := run([]string{"collect", "--home", root, "--config", cfg, "--db", filepath.Join(root, name+".db"), "--web-dir", dest, "--quiet"}, &out, &errs); code != 0 {
				t.Fatalf("collect failed %d: %s", code, errs.String())
			}
			if strings.Contains(errs.String(), "클라우드 전송 설정") != opt || strings.Contains(errs.String(), "invalid.example") {
				t.Fatalf("unexpected export diagnostic: %q", errs.String())
			}
			for _, name := range []string{"index.html", "data.json", "sw.js"} {
				if _, err := os.Stat(filepath.Join(dest, name)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
