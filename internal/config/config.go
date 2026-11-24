// 패키지 config는 수집 계정 설정을 읽는다.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Account struct {
	Home string `json:"home"`
	Name string `json:"name"`
	ID   string `json:"-"`
}
type Config struct {
	Codex             []Account `json:"codex"`
	SkipAutoDiscovery bool      `json:"skip_auto_discovery"`
}

func DefaultPath(home, env, fallback string) string {
	if env == "" {
		env = filepath.Join(home, fallback)
	}
	return filepath.Join(env, "tokennori", "config.json")
}
func Load(path, home string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("설정 해석: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return c, fmt.Errorf("설정 읽기: %w", err)
	}
	seen := map[string]bool{}
	accounts := []Account{}
	add := func(a Account) {
		if a.Home == "~" {
			a.Home = home
		} else if strings.HasPrefix(a.Home, "~/") {
			a.Home = filepath.Join(home, a.Home[2:])
		}
		if a.Home == "" {
			return
		}
		a.Home = filepath.Clean(a.Home)
		if !filepath.IsAbs(a.Home) {
			a.Home = filepath.Join(home, a.Home)
		}
		if seen[a.Home] {
			return
		}
		seen[a.Home] = true
		a.ID = filepath.Base(a.Home)
		if a.Name == "" {
			a.Name = a.ID
		}
		accounts = append(accounts, a)
	}
	for _, a := range c.Codex {
		add(a)
	}
	if !c.SkipAutoDiscovery {
		entries, e := os.ReadDir(home)
		if e != nil && !os.IsNotExist(e) {
			return c, fmt.Errorf("계정 찾기: %w", e)
		}
		for _, v := range entries {
			if v.IsDir() && (v.Name() == ".codex" || strings.HasPrefix(v.Name(), ".codex-")) {
				p := filepath.Join(home, v.Name())
				if s, e := os.Stat(filepath.Join(p, "sessions")); e == nil && s.IsDir() {
					add(Account{Home: p})
				}
			}
		}
	}
	c.Codex = accounts
	return c, nil
}
