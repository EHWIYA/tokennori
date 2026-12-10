// 패키지 config는 수집 계정 설정을 읽는다.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Account struct {
	Home      string            `json:"home"`
	Name      string            `json:"name"`
	ID        string            `json:"-"`
	Providers map[string]string `json:"providers,omitempty"`
	// StoreID는 기록을 묶는 계정 키다. 비우면 홈 폴더 이름을 쓴다.
	// 홈 폴더를 옮겨도 예전 키를 적어 두면 기록이 이어지고 중복 집계되지 않는다.
	StoreID string `json:"id,omitempty"`
	// Hidden이면 수집하지 않고 화면·상태·요약에서도 뺀다. 쌓인 기록은 지우지 않는다.
	Hidden bool `json:"hidden,omitempty"`
}

// Price는 100만 토큰당 USD다. nil은 미설정이고 명시한 0은 무료다.
type Price struct {
	Input       *float64 `json:"input"`
	CachedInput *float64 `json:"cached_input"`
	CacheWrite  *float64 `json:"cache_write"`
	Output      *float64 `json:"output"`
}
type Config struct {
	Prices            map[string]Price `json:"prices,omitempty"`
	QuietHours        string           `json:"quiet_hours,omitempty"`
	WebDir            string           `json:"web_dir"`
	Timezone          string           `json:"timezone"`
	Codex             []Account        `json:"codex"`
	Claude            []Account        `json:"claude"`
	Hermes            []Account        `json:"hermes"`
	OfficialLimits    *bool            `json:"official_limits"`
	SkipAutoDiscovery bool             `json:"skip_auto_discovery"`
	// CloudRealNames면 클라우드 화면에 계정·프로젝트·모델 이름을 가명 대신 그대로 보낸다.
	CloudRealNames bool `json:"cloud_real_names,omitempty"`
	// Projects는 여러 작업 폴더를 한 프로젝트 이름으로 묶는다. 예: {"샘플 프로젝트": ["~/examples/sample-web", "~/examples/sample-api"]}
	Projects map[string][]string `json:"projects,omitempty"`
	// Push를 켜면 한도 알림을 휴대폰 푸시로 보낸다(수신기·nginx 설정이 함께 필요, docs/DEPLOY.md).
	Push bool `json:"push"`
	// Home은 물결표(~)와 프로젝트 이름을 풀 때 쓰는 홈 폴더다.
	Home string `json:"-"`
	// PushKey는 실행 중에 채우는 알림 공개 키다(화면이 구독할 때 쓴다).
	PushKey string `json:"-"`
	hidden  map[string]bool
}

// Hidden은 숨긴 계정의 기록인지 알려 준다. Hermes는 "프로필:제공사" 키의 프로필로 판단한다.
func (c Config) Hidden(source, id string) bool {
	if source == "hermes" {
		id, _, _ = strings.Cut(id, ":")
	}
	return c.hidden[source+"\x00"+id]
}

// HiddenFilter는 숨긴 계정을 빼는 SQL 조건(앞에 AND 포함)과 인자를 돌려준다.
func (c Config) HiddenFilter() (string, []any) {
	var parts []string
	var args []any
	for k := range c.hidden {
		source, id, _ := strings.Cut(k, "\x00")
		if source == "hermes" {
			parts = append(parts, "(source=? AND (account=? OR account LIKE ?))")
			args = append(args, source, id, id+":%")
		} else {
			parts = append(parts, "(source=? AND account=?)")
			args = append(args, source, id)
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	sort.Strings(parts)
	return " AND NOT (" + strings.Join(parts, " OR ") + ")", args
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
	if _, err := QuietAt(c.QuietHours, c.Timezone, time.Time{}); err != nil {
		return c, err
	}
	for model, p := range c.Prices {
		for _, rate := range []*float64{p.Input, p.CachedInput, p.CacheWrite, p.Output} {
			if rate != nil && *rate < 0 {
				return c, fmt.Errorf("%s 모델의 단가는 0 이상이어야 합니다", model)
			}
		}
	}
	c.Home = home
	configuredClaude, configuredHermes := c.Claude, c.Hermes
	seen := map[string]bool{}
	accounts := []Account{}
	hermesAccounts := false
	c.hidden = map[string]bool{}
	source := "codex"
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
		if a.StoreID != "" {
			a.ID = a.StoreID
		}
		if hermesAccounts && a.ID == ".hermes" {
			a.ID = "default"
		}
		if a.Hidden {
			c.hidden[source+"\x00"+a.ID] = true
			return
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
	source = "claude"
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
	source = "hermes"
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
	accounts, tool := c.Codex, "Codex"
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

// workspaceDirs는 그 아래 한 단계가 프로젝트 이름인 폴더다(예: ~/apps/<이름>).
var workspaceDirs = map[string]bool{"apps": true, "projects": true, "src": true, "code": true, "repos": true, "work": true, "dev": true}

// Project는 작업 폴더를 프로젝트 이름으로 바꾼다.
//   - 설정 projects에 걸리면 그 이름(가장 긴 경로가 먼저)
//   - ~/apps/<이름>/… 처럼 작업 폴더 아래면 <이름>, 홈 아래 다른 폴더면 첫 폴더 이름
//   - 홈 자체나 숨김 폴더(~/.hermes 등)는 "일반", 홈 밖은 "기타", 기록이 없으면 "알 수 없음"
func (c Config) Project(cwd string) string {
	if cwd == "" {
		return "알 수 없음"
	}
	cwd = filepath.Clean(cwd)
	best, bestLen := "", -1
	for name, paths := range c.Projects {
		for _, p := range paths {
			p = filepath.Clean(ExpandHome(p, c.Home))
			if (cwd == p || strings.HasPrefix(cwd, p+string(filepath.Separator))) && (len(p) > bestLen || len(p) == bestLen && name < best) {
				best, bestLen = name, len(p)
			}
		}
	}
	if best != "" {
		return best
	}
	if c.Home == "" {
		return filepath.Base(cwd)
	}
	rel, err := filepath.Rel(filepath.Clean(c.Home), cwd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "기타"
	}
	if rel == "." {
		return "일반"
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if strings.HasPrefix(parts[0], ".") {
		return "일반"
	}
	if workspaceDirs[parts[0]] && len(parts) > 1 {
		return parts[1]
	}
	return parts[0]
}
