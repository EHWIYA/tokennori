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
		dsn := ""
		if opt {
			name = "enabled"
			// 인증서 검증 없는 주소는 접속하지 않고 설정 오류만 남긴다.
			dsn = "postgresql://writer:fixture@example.com/app?sslmode=disable"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("CREDENTIALS_DIRECTORY", "")
			t.Setenv("TOKENNORI_CLOUD_DATABASE_URL", dsn)
			t.Setenv("TOKENNORI_CLOUD_PSEUDONYM_KEY", "")
			cfg := filepath.Join(root, name+".json")
			if err := os.WriteFile(cfg, []byte(`{"timezone":"UTC","official_limits":false,"skip_auto_discovery":true}`), 0600); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(root, name)
			var out, errs bytes.Buffer
			if code := run([]string{"collect", "--home", root, "--config", cfg, "--db", filepath.Join(root, name+".db"), "--web-dir", dest, "--quiet"}, &out, &errs); code != 0 {
				t.Fatalf("collect failed %d: %s", code, errs.String())
			}
			if strings.Contains(errs.String(), "클라우드 전송 설정") != opt || strings.Contains(errs.String(), "example.com") {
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
