package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/xtls/xray-core/core"
)

type State struct {
	Enabled      bool       `json:"enabled"`
	Selected     int        `json:"selected"`
	SubURL       string     `json:"subURL"`
	Subs         []SavedSub `json:"subs,omitempty"`
	PingMode     string     `json:"pingMode,omitempty"`
	SplitEnabled bool       `json:"splitEnabled,omitempty"`
	SplitDomains []string   `json:"splitDomains,omitempty"`
	SplitIPs     []string   `json:"splitIPs,omitempty"`
}

// SavedSub is a subscription URL remembered by the panel so it can be
// reopened or deleted without retyping the link. Only the active subscription
// keeps full metadata and servers in meta.json.
type SavedSub struct {
	URL       string `json:"url"`
	Title     string `json:"title,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
	Servers   int    `json:"servers,omitempty"`
}

type App struct {
	dir        string
	listen     string
	noIptables bool
	mu         sync.Mutex
	authMu     sync.Mutex
	authSecret []byte
	startedAt  int64
	state      State
	meta       SubMeta
	inst       *core.Instance
	lastErr    string
	log        *LogBuf
	speed      speedMeter
	splitBypass []string
}

func newApp(dir, listen string, noIpt bool) *App {
	a := &App{dir: dir, listen: listen, noIptables: noIpt, log: newLogBuf(dir)}
	a.state.Selected = -1
	a.loadState()
	a.loadMeta()
	go a.splitLoop()
	return a
}

func writeJSONFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o666); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (a *App) loadState() {
	raw, err := os.ReadFile(filepath.Join(a.dir, "state.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &a.state)
	}
	if a.state.Selected < -1 {
		a.state.Selected = -1
	}
}

func (a *App) saveStateLocked() {
	if err := writeJSONFile(filepath.Join(a.dir, "state.json"), &a.state); err != nil {
		a.log.Logf("ошибка записи state.json: %v", err)
	}
}

func (a *App) findSubLocked(url string) int {
	for i := range a.state.Subs {
		if a.state.Subs[i].URL == url {
			return i
		}
	}
	return -1
}

func (a *App) rememberSubLocked(url, title string, updatedAt int64, servers int) {
	if url == "" {
		return
	}
	i := a.findSubLocked(url)
	if i < 0 {
		a.state.Subs = append(a.state.Subs, SavedSub{URL: url})
		i = len(a.state.Subs) - 1
	}
	s := &a.state.Subs[i]
	if title != "" || s.Title == "" {
		s.Title = title
	}
	if updatedAt > 0 {
		s.UpdatedAt = updatedAt
	}
	if servers > 0 {
		s.Servers = servers
	}
}

func (a *App) loadMeta() {
	raw, err := os.ReadFile(filepath.Join(a.dir, "meta.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &a.meta)
	}
	if a.state.SubURL == "" && a.meta.URL != "" {
		a.state.SubURL = a.meta.URL
	}
	// Migrate a legacy single-URL install into the saved subscriptions list.
	if a.state.SubURL != "" && a.findSubLocked(a.state.SubURL) < 0 {
		sub := SavedSub{URL: a.state.SubURL}
		if a.meta.URL == a.state.SubURL {
			sub.Title = a.meta.Title
			sub.UpdatedAt = a.meta.UpdatedAt
			sub.Servers = len(a.meta.Servers)
		}
		a.state.Subs = append(a.state.Subs, sub)
		a.saveStateLocked()
	}
}

func (a *App) saveMetaLocked() {
	if err := writeJSONFile(filepath.Join(a.dir, "meta.json"), &a.meta); err != nil {
		a.log.Logf("ошибка записи meta.json: %v", err)
	}
}

func (a *App) selectedLabelLocked() string {
	if a.state.Selected >= 0 && a.state.Selected < len(a.meta.Servers) {
		return a.meta.Servers[a.state.Selected].Name
	}
	return "авто (лучший пинг)"
}

func (a *App) startVPNLocked() error {
	if a.inst != nil {
		return nil
	}
	if len(a.meta.Servers) == 0 {
		return errors.New("сначала загрузите подписку")
	}
	cfgBytes, err := buildXrayConfig(&a.meta, a.state.Selected, a.dir)
	if err != nil {
		return err
	}
	_ = os.WriteFile(filepath.Join(a.dir, "config.json"), cfgBytes, 0o644)
	inst, err := core.StartInstance("json", cfgBytes)
	if err != nil {
		return fmt.Errorf("xray: %w", err)
	}
	a.inst = inst
	if !a.noIptables {
		var bypass []string
		if a.state.SplitEnabled {
			bypass = resolveBypass(a.state.SplitDomains, a.state.SplitIPs)
		}
		if err := applyIPTables(serverIPs(a.meta.Servers), bypass); err != nil {
			_ = inst.Close()
			a.inst = nil
			return fmt.Errorf("iptables: %w", err)
		}
		a.splitBypass = bypass
	}
	a.startedAt = time.Now().Unix()
	a.state.Enabled = true
	a.state.SubURL = a.meta.URL
	a.lastErr = ""
	a.saveStateLocked()
	a.log.Logf("VPN включён: серверов=%d, режим=%s", len(a.meta.Servers), a.selectedLabelLocked())
	return nil
}

func (a *App) stopVPNLocked() {
	if !a.noIptables {
		clearIPTables()
	}
	if a.inst != nil {
		_ = a.inst.Close()
		a.inst = nil
	}
	a.startedAt = 0
	a.state.Enabled = false
	a.saveStateLocked()
	a.log.Logf("VPN выключен")
}

func (a *App) autoStart() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.state.Enabled {
		return
	}
	if len(a.meta.Servers) == 0 {
		a.state.Enabled = false
		a.saveStateLocked()
		return
	}
	if err := a.startVPNLocked(); err != nil {
		a.lastErr = err.Error()
		a.log.Logf("автозапуск не удался: %v", err)
	}
}

func (a *App) retryLoop() {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	lastFail := ""
	for range t.C {
		a.mu.Lock()
		if a.state.Enabled && a.inst == nil && len(a.meta.Servers) > 0 {
			if err := a.startVPNLocked(); err != nil {
				msg := err.Error()
				if msg != lastFail {
					a.log.Logf("повторный запуск не удался: %v", err)
					lastFail = msg
				}
				a.lastErr = msg
			} else {
				lastFail = ""
			}
		}
		a.mu.Unlock()
	}
}
