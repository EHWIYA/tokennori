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
	Home      string            `json:"home"`
	Name      string            `json:"name"`
	ID        string            `json:"-"`
	Providers map[string]string `json:"providers,omitempty"`
}
type Config struct {
	WebDir            string    `json:"web_dir"`
	Timezone          string    `json:"timezone"`
	Codex             []Account `json:"codex"`
	Claude            []Account `json:"claude"`
	Hermes            []Account `json:"hermes"`
	OfficialLimits    *bool     `json:"official_limits"`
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
	configuredClaude, configuredHermes := c.Claude, c.Hermes
	seen := map[string]bool{}
	accounts := []Account{}
	hermesAccounts := false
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
		if hermesAccounts && a.ID == ".hermes" {
			a.ID = "default"
		}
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
	seen = map[string]bool{}
	accounts = nil
	for _, a := range configuredClaude {
		add(a)
	}
	if !c.SkipAutoDiscovery {
		entries, e := os.ReadDir(home)
		if e != nil && !os.IsNotExist(e) {
			return c, fmt.Errorf("계정 찾기: %w", e)
		}
		for _, v := range entries {
			if v.IsDir() && (v.Name() == ".claude" || strings.HasPrefix(v.Name(), ".claude-")) {
				p := filepath.Join(home, v.Name())
				if info, e := os.Stat(filepath.Join(p, "projects")); e == nil && info.IsDir() {
					add(Account{Home: p})
				}
			}
		}
	}
	c.Claude = accounts
	seen = map[string]bool{}
	accounts = nil
	hermesAccounts = true
	for _, a := range configuredHermes {
		add(a)
	}
	if !c.SkipAutoDiscovery {
		root := filepath.Join(home, ".hermes")
		if info, e := os.Stat(filepath.Join(root, "state.db")); e == nil && info.Mode().IsRegular() {
			add(Account{Home: root})
		}
		entries, e := os.ReadDir(filepath.Join(root, "profiles"))
		if e != nil && !os.IsNotExist(e) {
			return c, fmt.Errorf("계정 찾기: %w", e)
		}
		for _, v := range entries {
			if v.IsDir() {
				p := filepath.Join(root, "profiles", v.Name())
				if info, e := os.Stat(filepath.Join(p, "state.db")); e == nil && info.Mode().IsRegular() {
					add(Account{Home: p})
				}
			}
		}
	}
	c.Hermes = accounts
	return c, nil
}

// Label은 저장된 계정을 구독 이름과 도구 이름으로 바꾼다.
func (c Config) Label(source, id string) (string, string) {
	accounts, tool := c.Codex, "CLI"
	if source == "claude" {
		accounts, tool = c.Claude, "Claude Code"
	}
	base, provider := id, ""
	if source == "hermes" {
		accounts = c.Hermes
		base, provider, _ = strings.Cut(id, ":")
		tool = base
	}
	name := base
	for _, a := range accounts {
		if a.ID == base {
			if a.Name != "" {
				name = a.Name
			}
			if source == "hermes" {
				tool = name
				if v := a.Providers[provider]; v != "" {
					return v, tool
				}
			}
			break
		}
	}
	if source == "hermes" && provider != "" {
		name += " · " + provider
	}
	return name, tool
}

// ExpandHome은 물결표로 시작하는 경로를 확장한다.
func ExpandHome(path, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	return path
}

// LimitsEnabled는 설정이 없으면 공식 조회를 켠다.
func (c Config) LimitsEnabled() bool { return c.OfficialLimits == nil || *c.OfficialLimits }
