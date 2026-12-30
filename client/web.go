package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

//go:embed icon.png
var iconPNG []byte

type serverView struct {
	Index    int    `json:"index"`
	Tag      string `json:"tag"`
	Name     string `json:"name"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Security string `json:"security"`
	Type     string `json:"type"`
}

type statusResp struct {
	Enabled   bool         `json:"enabled"`
	Running   bool         `json:"running"`
	Selected  int          `json:"selected"`
	SubURL    string       `json:"subURL"`
	Title     string       `json:"title"`
	Expire    int64        `json:"expire"`
	Upload    int64        `json:"upload"`
	Download  int64        `json:"download"`
	Total     int64        `json:"total"`
	Uptime    int64        `json:"uptime"`
	UpdatedAt int64        `json:"updatedAt"`
	Announce  string       `json:"announce,omitempty"`
	WebPage   string       `json:"webpage,omitempty"`
	Servers   []serverView `json:"servers"`
	Subs      []SavedSub   `json:"subs"`
	LastError string       `json:"lastError,omitempty"`
	Iptables  bool         `json:"iptables"`
}

func (a *App) statusLocked() statusResp {
	st := statusResp{
		Enabled:   a.state.Enabled,
		Running:   a.inst != nil,
		Selected:  a.state.Selected,
		SubURL:    a.state.SubURL,
		Title:     a.meta.Title,
		Expire:    a.meta.Expire,
		Upload:    a.meta.Upload,
		Download:  a.meta.Download,
		Total:     a.meta.Total,
		UpdatedAt: a.meta.UpdatedAt,
		Announce:  a.meta.Announce,
		WebPage:   a.meta.WebPage,
		LastError: a.lastErr,
		Iptables:  !a.noIptables,
		Subs:      append([]SavedSub{}, a.state.Subs...),
	}
	if a.inst != nil && a.startedAt > 0 {
		if up := time.Now().Unix() - a.startedAt; up > 0 {
			st.Uptime = up
		}
	}
	for i, s := range a.meta.Servers {
		st.Servers = append(st.Servers, serverView{
			Index: i, Tag: s.Tag, Name: s.Name, Address: s.Address,
			Port: s.Port, Security: s.Security, Type: s.Type,
		})
	}
	return st
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *App) routes() *http.ServeMux {
	mux := http.NewServeMux()
	// /healthz is intentionally unauthenticated and carries no state: the TV
	// watchdog, service.js and the installer poll it to see if the app is up.
	mux.HandleFunc("/healthz", a.handleHealthz)
	mux.HandleFunc("/icon.png", a.handleIcon)
	mux.HandleFunc("/auth", a.handleAuthPage)
	mux.HandleFunc("/auth/logout", a.handleLogout)
	mux.HandleFunc("/", a.withAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, indexHTML)
	}))
	mux.HandleFunc("/api/status", a.withAuth(a.handleStatus))
	mux.HandleFunc("/api/sub", a.withAuth(a.handleSub))
	mux.HandleFunc("/api/sub/delete", a.withAuth(a.handleSubDelete))
	mux.HandleFunc("/api/select", a.withAuth(a.handleSelect))
	mux.HandleFunc("/api/toggle", a.withAuth(a.handleToggle))
	mux.HandleFunc("/api/ip", a.withAuth(a.handleIP))
	mux.HandleFunc("/api/ping", a.withAuth(a.handlePing))
	mux.HandleFunc("/api/log", a.withAuth(a.handleLog))
	return mux
}

func (a *App) handleIcon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(iconPNG)
}

func (a *App) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) handleStatus(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	st := a.statusLocked()
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, st)
}

func (a *App) handleSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	subURL := strings.TrimSpace(req.URL)
	if !strings.HasPrefix(subURL, "http://") && !strings.HasPrefix(subURL, "https://") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ссылка должна начинаться с http:// или https://"})
		return
	}

	a.mu.Lock()
	a.log.Logf("загрузка подписки: %s", subURL)
	meta, err := fetchSubscription(subURL)
	if err != nil {
		a.lastErr = "подписка: " + err.Error()
		a.log.Logf("ошибка подписки: %v", err)
		st := a.statusLocked()
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, st)
		return
	}
	wasRunning := a.inst != nil
	meta.URL = subURL
	a.meta = *meta
	a.state.SubURL = subURL
	a.rememberSubLocked(subURL, meta.Title, meta.UpdatedAt, len(meta.Servers))
	if a.state.Selected >= len(meta.Servers) {
		a.state.Selected = -1
	}
	a.saveMetaLocked()
	a.log.Logf("подписка загружена: %q, серверов=%d", meta.Title, len(meta.Servers))
	if wasRunning {
		a.stopVPNLocked()
		if err := a.startVPNLocked(); err != nil {
			a.lastErr = err.Error()
			a.state.Enabled = false
			a.saveStateLocked()
			a.log.Logf("перезапуск после подписки: %v", err)
		}
	} else {
		a.saveStateLocked()
	}
	st := a.statusLocked()
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, st)
}

func (a *App) handleSubDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	target := strings.TrimSpace(req.URL)
	if target == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "не указана ссылка подписки"})
		return
	}
	a.mu.Lock()
	idx := a.findSubLocked(target)
	if idx < 0 {
		a.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "подписка не найдена"})
		return
	}
	a.state.Subs = append(a.state.Subs[:idx], a.state.Subs[idx+1:]...)
	if a.state.SubURL == target {
		if a.inst != nil || a.state.Enabled {
			a.stopVPNLocked()
		}
		a.state.SubURL = ""
		a.state.Selected = -1
		a.state.Enabled = false
		a.meta = SubMeta{}
		a.lastErr = ""
		_ = os.Remove(filepath.Join(a.dir, "config.json"))
		a.saveMetaLocked()
		a.log.Logf("подписка удалена (активная): %s", target)
	} else {
		a.log.Logf("подписка удалена: %s", target)
	}
	a.saveStateLocked()
	st := a.statusLocked()
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, st)
}

func (a *App) handleSelect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	var req struct {
		Selected int `json:"selected"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	a.mu.Lock()
	if req.Selected < -1 || req.Selected >= len(a.meta.Servers) {
		a.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный номер сервера"})
		return
	}
	wasRunning := a.inst != nil
	if wasRunning {
		a.stopVPNLocked()
	}
	a.state.Selected = req.Selected
	a.saveStateLocked()
	if wasRunning {
		if err := a.startVPNLocked(); err != nil {
			a.lastErr = err.Error()
			a.state.Enabled = false
			a.saveStateLocked()
			a.log.Logf("переключение сервера: %v", err)
		}
	}
	a.log.Logf("выбран сервер: %s", a.selectedLabelLocked())
	st := a.statusLocked()
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, st)
}

func (a *App) handleToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	a.mu.Lock()
	if req.Enabled {
		if err := a.startVPNLocked(); err != nil {
			a.lastErr = err.Error()
			a.state.Enabled = false
			a.saveStateLocked()
			a.log.Logf("ошибка включения: %v", err)
		}
	} else {
		a.stopVPNLocked()
		a.lastErr = ""
	}
	st := a.statusLocked()
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, st)
}

func (a *App) handleIP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	running := a.inst != nil
	a.mu.Unlock()
	if !running {
		writeJSON(w, http.StatusOK, map[string]string{"error": "VPN выключен"})
		return
	}
	ip, err := checkProxyIP()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ip": ip})
}

func checkProxyIP() (string, error) {
	d, err := proxy.SOCKS5("tcp", "127.0.0.1:"+itoa(socksPort), nil, &net.Dialer{Timeout: 8 * time.Second})
	if err != nil {
		return "", err
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return d.Dial(network, addr)
		},
		DisableKeepAlives: true,
	}
	client := &http.Client{Transport: tr, Timeout: 15 * time.Second}
	resp, err := client.Get("https://api.ipify.org")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("api.ipify.org: HTTP " + resp.Status)
	}
	return strings.TrimSpace(string(body)), nil
}

func (a *App) handlePing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	var req struct {
		Index int `json:"index"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<14)).Decode(&req)
	a.mu.Lock()
	servers := append([]Server(nil), a.meta.Servers...)
	a.mu.Unlock()
	type job struct {
		idx int
		srv Server
	}
	jobs := make([]job, 0, len(servers))
	if req.Index >= 0 && req.Index < len(servers) {
		jobs = append(jobs, job{req.Index, servers[req.Index]})
	} else if req.Index < 0 {
		for i, s := range servers {
			jobs = append(jobs, job{i, s})
		}
	}
	res := make(map[string]int64, len(jobs))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for _, j := range jobs {
		wg.Add(1)
		go func(j job) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(j.srv.Address, strconv.Itoa(j.srv.Port)), 1500*time.Millisecond)
			ms := int64(-1)
			if err == nil {
				ms = time.Since(start).Milliseconds()
				if ms < 1 {
					ms = 1
				}
				_ = conn.Close()
			}
			mu.Lock()
			res[strconv.Itoa(j.idx)] = ms
			mu.Unlock()
		}(j)
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"pings": res})
}

func (a *App) handleLog(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	appLines := a.log.Tail(120)
	a.mu.Unlock()
	xrayLines := tailFile(a.dir+"/xray.log", 100)
	writeJSON(w, http.StatusOK, map[string]any{"app": appLines, "xray": xrayLines})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

const indexHTML = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="theme-color" content="#0d1117">
<title>SamXrayTV — VLESS клиент</title>
<link rel="icon" type="image/png" href="/icon.png">
<link rel="apple-touch-icon" href="/icon.png">
<style>
:root {
  color-scheme: dark;
  --bg: #0d1117;
  --bg-deep: #010409;
  --card: #161b22;
  --card-2: #1b222c;
  --line: #30363d;
  --line-soft: #21262d;
  --text: #e6edf3;
  --muted: #8b949e;
  --dim: #6e7681;
  --accent: #388bfd;
  --accent-2: #58a6ff;
  --accent-soft: rgba(56, 139, 253, .14);
  --green: #3fb950;
  --green-soft: rgba(63, 185, 80, .14);
  --red: #f85149;
  --red-soft: rgba(248, 81, 73, .14);
  --amber: #d29922;
  --violet: #a371f7;
  --radius: 14px;
}
* { box-sizing: border-box; }
html, body { min-height: 100%; }
body {
  margin: 0;
  font: 15px/1.45 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
  background:
    radial-gradient(900px 480px at 18% -10%, rgba(56, 139, 253, .10), transparent 62%),
    radial-gradient(760px 420px at 95% 15%, rgba(163, 113, 247, .07), transparent 60%),
    var(--bg);
  color: var(--text);
  -webkit-font-smoothing: antialiased;
}
button, input { font: inherit; }
button { cursor: pointer; }
[hidden] { display: none !important; }

/* header */
.top {
  position: sticky; top: 0; z-index: 30;
  display: flex; align-items: center; gap: 18px;
  padding: 12px 22px;
  background: rgba(13, 17, 23, .86);
  border-bottom: 1px solid var(--line-soft);
  backdrop-filter: blur(14px);
}
.brand { display: flex; align-items: center; gap: 10px; min-width: 0; }
.brand-mark {
  width: 42px; height: 42px; flex: 0 0 auto;
  display: block; object-fit: contain;
  filter: drop-shadow(0 0 12px rgba(88, 166, 255, .35));
}
.brand-name { font-weight: 700; font-size: 17px; letter-spacing: .2px; line-height: 1.15; }
.brand-sub { font-size: 10px; color: var(--dim); letter-spacing: 1.6px; text-transform: uppercase; }
.tabs { display: flex; align-items: center; gap: 4px; flex: 1 1 auto; min-width: 0; }
.tab {
  display: inline-flex; align-items: center; gap: 7px;
  border: 0; background: transparent; color: var(--muted);
  padding: 9px 14px; border-radius: 10px; font-weight: 600; font-size: 14px;
  position: relative; white-space: nowrap;
}
.tab svg { width: 16px; height: 16px; opacity: .85; }
.tab:hover { color: var(--text); background: rgba(255, 255, 255, .04); }
.tab.on { color: var(--accent-2); background: var(--accent-soft); }
.tab.on::after {
  content: ""; position: absolute; left: 16px; right: 16px; bottom: -6px; height: 2px;
  border-radius: 2px; background: var(--accent); box-shadow: 0 0 12px var(--accent);
}
.nav-badge {
  font-size: 10.5px; font-weight: 700; color: var(--muted);
  background: rgba(255, 255, 255, .07); border-radius: 999px; padding: 1px 7px;
}
.tab.on .nav-badge { color: var(--accent-2); background: rgba(56, 139, 253, .2); }
.top-right { display: flex; align-items: center; gap: 10px; margin-left: auto; }
.pill {
  display: inline-flex; align-items: center; gap: 7px;
  padding: 7px 12px; border-radius: 999px; font-size: 12.5px; font-weight: 600;
  border: 1px solid var(--line); background: var(--card); color: var(--muted);
  white-space: nowrap;
}
.pill-dot { width: 8px; height: 8px; border-radius: 50%; background: var(--dim); }
.pill.on { color: var(--green); border-color: rgba(63, 185, 80, .45); background: var(--green-soft); }
.pill.on .pill-dot { background: var(--green); box-shadow: 0 0 9px var(--green); }
.pill.wait { color: var(--amber); border-color: rgba(210, 153, 34, .45); background: rgba(210, 153, 34, .12); }
.pill.wait .pill-dot { background: var(--amber); animation: blink 1.1s infinite; }
@keyframes blink { 50% { opacity: .25; } }

/* buttons */
.btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 7px;
  border: 1px solid var(--line); background: var(--card-2); color: var(--text);
  border-radius: 10px; padding: 10px 16px; font-size: 14px; font-weight: 600;
  transition: background .15s, border-color .15s, transform .05s;
  white-space: nowrap;
}
.btn:hover { background: #232b36; border-color: #3d444d; }
.btn:active { transform: translateY(1px); }
.btn:disabled { opacity: .55; cursor: default; }
.btn-sm { padding: 7px 12px; font-size: 13px; border-radius: 9px; }
.btn-primary {
  background: linear-gradient(180deg, #388bfd, #2f6fe0);
  border-color: #4c9aff; color: #fff;
  box-shadow: 0 4px 18px rgba(56, 139, 253, .28);
}
.btn-primary:hover { background: linear-gradient(180deg, #4c9aff, #388bfd); border-color: #6cb0ff; }
.btn-ghost { background: rgba(22, 27, 34, .75); }
.btn-violet { color: #c9a8ff; border-color: rgba(163, 113, 247, .35); background: rgba(163, 113, 247, .10); }
.btn-violet:hover { background: rgba(163, 113, 247, .18); border-color: rgba(163, 113, 247, .55); }
.btn-danger { background: var(--red-soft); border-color: rgba(248, 81, 73, .45); color: #ff8b82; }
.btn-danger:hover { background: rgba(248, 81, 73, .22); border-color: rgba(248, 81, 73, .7); }
.btn-mini { padding: 6px 10px; font-size: 12.5px; border-radius: 8px; }
.btn-icon { width: 34px; height: 34px; padding: 0; border-radius: 9px; }
.btn-icon svg { width: 17px; height: 17px; display: block; }
.btn-icon.spinning svg { animation: spin .8s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
.lat { flex: 0 0 auto; font-size: 11.5px; font-weight: 700; font-variant-numeric: tabular-nums; padding: 2px 8px; border-radius: 999px; border: 1px solid var(--line); background: rgba(255,255,255,.04); color: var(--muted); white-space: nowrap; }
.lat.ok { color: var(--green); border-color: rgba(63,185,80,.35); background: var(--green-soft); }
.lat.mid { color: var(--amber); border-color: rgba(210,153,34,.35); background: rgba(210,153,34,.10); }
.lat.bad { color: #ff8b82; border-color: rgba(248,81,73,.35); background: var(--red-soft); }
.lat.wait { color: var(--accent-2); border-color: rgba(56,139,253,.35); background: var(--accent-soft); }
.lat-dots { display: inline-flex; align-items: center; justify-content: center; gap: 4px; flex: 0 0 auto; width: 34px; opacity: 0; animation: latIn .2s ease forwards; animation-delay: var(--d, 0ms); }
.lat-dots i { width: 4px; height: 4px; border-radius: 50%; background: var(--accent-2); display: block; opacity: .35; animation: dotJump 1.9s infinite; animation-delay: var(--d, 0ms); }
.lat-dots i:nth-child(2) { animation-delay: calc(var(--d, 0ms) + 300ms); }
.lat-dots i:nth-child(3) { animation-delay: calc(var(--d, 0ms) + 600ms); }
@keyframes latIn { to { opacity: 1; } }
@keyframes dotJump {
  0% { transform: translateY(0); opacity: .35; }
  4% { transform: translateY(-5px); opacity: 1; }
  8% { transform: translateY(0); opacity: .35; }
  16%, 100% { transform: translateY(0); opacity: .35; }
}
.icon-btn {
  width: 34px; height: 34px; border-radius: 9px; border: 1px solid var(--line);
  background: var(--card-2); color: var(--muted); font-size: 20px; line-height: 1;
  display: grid; place-items: center;
}
.icon-btn:hover { color: var(--text); background: #232b36; }

/* shell */
.shell { max-width: 1120px; margin: 0 auto; padding: 26px 22px 70px; }
.view h1 { font-size: 24px; margin: 0 0 4px; letter-spacing: .2px; }
.muted { color: var(--muted); }
.small { font-size: 12.5px; }
.banner {
  margin-bottom: 16px; padding: 11px 14px; border-radius: 11px;
  border: 1px solid rgba(210, 153, 34, .4); background: rgba(210, 153, 34, .10);
  color: #e3b341; font-size: 13px;
}
.card {
  background: linear-gradient(180deg, rgba(22, 27, 34, .96), rgba(18, 23, 30, .96));
  border: 1px solid var(--line); border-radius: var(--radius);
  padding: 16px;
}
.card-title { font-weight: 700; font-size: 14px; margin-bottom: 6px; letter-spacing: .2px; }

/* home */
#view-home { min-height: calc(100vh - 200px); min-height: calc(100dvh - 200px); display: flex; flex-direction: column; justify-content: center; }
.home-grid { display: grid; grid-template-columns: 320px minmax(0, 1fr); gap: 26px; align-items: center; width: 100%; max-width: 940px; margin: 0 auto; }
.power-col { display: flex; flex-direction: column; align-items: center; padding-top: 6px; }
.power-wrap { position: relative; width: 210px; height: 210px; display: grid; place-items: center; margin: 6px 0 14px; }
.power-ring {
  position: absolute; inset: 0; border-radius: 50%;
  background: radial-gradient(circle, rgba(56, 139, 253, .14) 0%, rgba(56, 139, 253, .05) 46%, transparent 70%);
  transition: opacity .3s, transform .3s;
}
.power-ring::before, .power-ring::after {
  content: ""; position: absolute; border-radius: 50%; border: 1px solid rgba(56, 139, 253, .18);
}
.power-ring::before { inset: 10px; }
.power-ring::after { inset: 24px; border-color: rgba(56, 139, 253, .10); }
.power {
  position: relative; z-index: 1; width: 148px; height: 148px; border-radius: 50%;
  border: 1px solid rgba(56, 139, 253, .5);
  background:
    radial-gradient(circle at 50% 35%, rgba(88, 166, 255, .18), transparent 62%),
    linear-gradient(160deg, #1c2532, #131a24);
  color: var(--accent-2);
  display: grid; place-items: center;
  box-shadow: 0 0 0 9px rgba(56, 139, 253, .06), 0 0 34px rgba(56, 139, 253, .22), inset 0 1px 0 rgba(255, 255, 255, .08);
  transition: color .25s, border-color .25s, box-shadow .25s, background .25s, transform .08s;
}
.power:hover { transform: scale(1.025); }
.power:active { transform: scale(.98); }
.power svg { width: 56px; height: 56px; stroke: currentColor; stroke-width: 2.2; fill: none; stroke-linecap: round; filter: drop-shadow(0 0 10px rgba(56, 139, 253, .45)); }
.power:disabled { opacity: .65; }
body[data-state="on"] .power {
  color: var(--green); border-color: rgba(63, 185, 80, .55);
  background: radial-gradient(circle at 50% 35%, rgba(63, 185, 80, .22), transparent 62%), linear-gradient(160deg, #182720, #111a16);
  box-shadow: 0 0 0 9px rgba(63, 185, 80, .07), 0 0 38px rgba(63, 185, 80, .30), inset 0 1px 0 rgba(255, 255, 255, .08);
}
body[data-state="on"] .power svg { filter: drop-shadow(0 0 12px rgba(63, 185, 80, .55)); }
body[data-state="on"] .power-ring {
  background: radial-gradient(circle, rgba(63, 185, 80, .16) 0%, rgba(63, 185, 80, .05) 46%, transparent 70%);
}
body[data-state="on"] .power-ring::before { border-color: rgba(63, 185, 80, .22); }
body[data-state="on"] .power-ring::after { border-color: rgba(63, 185, 80, .12); }
body[data-state="wait"] .power { color: var(--amber); border-color: rgba(210, 153, 34, .5); }
.state-big { font-size: 23px; font-weight: 700; letter-spacing: .3px; color: var(--muted); }
body[data-state="on"] .state-big { color: var(--green); }
body[data-state="wait"] .state-big { color: var(--amber); }
.state-hint { font-size: 12.5px; color: var(--dim); margin-top: 3px; }
.power-actions { display: flex; gap: 10px; margin-top: 18px; }
.ip-line { min-height: 18px; margin-top: 12px; font-size: 12.5px; color: var(--accent-2); text-align: center; overflow-wrap: anywhere; }
.home-main { display: flex; flex-direction: column; gap: 14px; min-width: 0; }
.server-pick { padding: 0; overflow: hidden; cursor: pointer; transition: border-color .15s, transform .1s; }
.server-pick:hover { border-color: #3d444d; }
.server-pick:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
.pick-head {
  display: flex; justify-content: space-between; align-items: center;
  padding: 12px 16px; color: var(--muted); font-size: 12.5px;
  border-bottom: 1px solid var(--line-soft);
}
.chev { font-size: 20px; line-height: 1; color: var(--dim); }
.pick-body { display: flex; align-items: center; gap: 14px; padding: 16px; }
.flag {
  width: 48px; height: 48px; border-radius: 50%; flex: 0 0 auto;
  display: grid; place-items: center; font-size: 27px; line-height: 1;
  background: #1c2430; border: 1px solid var(--line); overflow: hidden;
}
.flag.sm { width: 36px; height: 36px; font-size: 20px; }
.pick-info { min-width: 0; flex: 1 1 auto; }
.pick-name { font-size: 18px; font-weight: 700; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pick-proto { display: flex; flex-wrap: wrap; gap: 6px; margin: 6px 0 4px; }
.pick-addr { font-size: 12.5px; color: var(--muted); font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; overflow-wrap: anywhere; }
.auto-badge {
  font-size: 11px; font-weight: 700; color: var(--accent-2);
  border: 1px solid rgba(56, 139, 253, .4); background: var(--accent-soft);
  padding: 3px 9px; border-radius: 999px;
}
.chip {
  display: inline-flex; align-items: center; font-size: 10.5px; font-weight: 700;
  letter-spacing: .4px; padding: 2px 7px; border-radius: 6px;
  color: var(--accent-2); background: var(--accent-soft); border: 1px solid rgba(56, 139, 253, .25);
}
.chip.sec { color: #d2a8ff; background: rgba(163, 113, 247, .12); border-color: rgba(163, 113, 247, .28); }
.chip.type { color: var(--green); background: var(--green-soft); border-color: rgba(63, 185, 80, .26); }
.stats { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; }
.stat { text-align: center; padding: 16px 10px; }
.stat-ico { font-size: 18px; line-height: 1; margin-bottom: 7px; font-weight: 700; }
.stat-ico.up { color: var(--accent-2); }
.stat-ico.down { color: var(--violet); }
.stat-ico.clock { color: var(--green); }
.stat-val { font-size: 18px; font-weight: 700; letter-spacing: .2px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.stat-label { font-size: 11.5px; color: var(--dim); margin-top: 3px; }
.sub-strip { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 14px; font-size: 12.5px; color: var(--muted); }
.sub-strip strong { color: var(--text); font-size: 13.5px; }
.sub-strip .dotsep { color: var(--line); }
.announce { flex-basis: 100%; color: #c9d1d9; background: rgba(56, 139, 253, .07); border-left: 2px solid var(--accent); border-radius: 0 8px 8px 0; padding: 8px 10px; white-space: pre-wrap; }
.err-card { border-color: rgba(248, 81, 73, .4); background: var(--red-soft); color: #ff938c; font-size: 12.5px; white-space: pre-wrap; }

/* servers */
.view-head { display: flex; justify-content: space-between; align-items: flex-end; gap: 16px; flex-wrap: wrap; margin-bottom: 18px; }
.server-tools { display: flex; gap: 10px; align-items: center; flex: 1 1 auto; justify-content: flex-end; min-width: 240px; }
.search { position: relative; flex: 1 1 260px; max-width: 420px; }
.search svg { position: absolute; left: 12px; top: 50%; width: 16px; height: 16px; transform: translateY(-50%); color: var(--dim); }
.search input { width: 100%; padding: 10px 12px 10px 36px; }
input[type="url"], input[type="text"], input:not([type]) {
  width: 100%; background: var(--bg-deep); color: var(--text);
  border: 1px solid var(--line); border-radius: 10px; padding: 11px 13px; font-size: 14px; outline: none;
  transition: border-color .15s, box-shadow .15s;
}
input:focus { border-color: var(--accent); box-shadow: 0 0 0 3px rgba(56, 139, 253, .16); }
input::placeholder { color: var(--dim); }
.groups { display: flex; flex-direction: column; gap: 18px; }
.group { border: 1px solid var(--line); border-radius: var(--radius); overflow: hidden; background: rgba(13, 17, 23, .35); }
.group-head {
  display: flex; align-items: center; gap: 12px; flex-wrap: wrap;
  padding: 13px 16px; background: rgba(22, 27, 34, .85); border-bottom: 1px solid var(--line-soft);
}
.group-dot { width: 9px; height: 9px; border-radius: 50%; background: var(--dim); flex: 0 0 auto; }
.group.active .group-dot { background: var(--green); box-shadow: 0 0 8px var(--green); }
.group-title-wrap { display: flex; align-items: center; gap: 10px; min-width: 0; flex: 1 1 220px; }
.group-title { font-weight: 700; font-size: 14.5px; display: flex; align-items: center; gap: 7px; flex-wrap: wrap; }
.group-sub { font-size: 11.5px; color: var(--dim); margin-top: 2px; overflow-wrap: anywhere; }
.group-actions { display: flex; gap: 8px; margin-left: auto; }
.badge {
  display: inline-block; font-size: 10.5px; font-weight: 700; color: var(--green);
  border: 1px solid rgba(63, 185, 80, .4); background: var(--green-soft);
  border-radius: 999px; padding: 1px 8px;
}
.srv-row {
  display: flex; align-items: center; gap: 12px; padding: 11px 16px;
  border-bottom: 1px solid var(--line-soft); cursor: pointer; transition: background .12s;
  width: 100%; background: transparent; border-left: 0; border-right: 0; border-top: 0; color: inherit; text-align: left;
}
.srv-row:last-child { border-bottom: 0; }
.srv-row:hover { background: rgba(56, 139, 253, .06); }
.srv-row.sel { background: rgba(56, 139, 253, .10); box-shadow: inset 3px 0 0 var(--accent); }
.srv-main { min-width: 0; flex: 1 1 auto; }
.srv-name { font-weight: 600; font-size: 14px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.srv-meta { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin-top: 4px; font-size: 11px; color: var(--dim); }
.srv-meta .mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
.srv-check { color: var(--accent-2); font-size: 18px; flex: 0 0 auto; }
.srv-arrow { color: var(--dim); font-size: 18px; flex: 0 0 auto; }
.srv-row.inactive { cursor: default; color: var(--dim); padding: 13px 16px; }
.empty { color: var(--dim); font-size: 13px; padding: 14px 16px; }

/* settings */
.settings-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; margin-top: 16px; align-items: start; }
.settings-grid .wide { grid-column: 1 / -1; }
.row { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.add-row { margin-top: 12px; }
.add-row input { flex: 1 1 240px; }
.subrow { display: flex; gap: 10px; align-items: center; justify-content: space-between; padding: 12px 0; border-top: 1px solid var(--line-soft); }
.subrow:first-child { border-top: 0; padding-top: 0; }
.subrow:last-child { padding-bottom: 0; }
.subinfo { min-width: 0; flex: 1 1 auto; }
.subtitle { font-weight: 600; overflow-wrap: anywhere; }
.suburl { font-size: 12px; color: var(--dim); overflow-wrap: anywhere; margin-top: 2px; }
.submeta { font-size: 12px; color: var(--muted); margin-top: 2px; }
.subactions { display: flex; gap: 8px; flex: 0 0 auto; }
.kv { display: flex; justify-content: space-between; gap: 12px; padding: 8px 0; border-bottom: 1px solid var(--line-soft); font-size: 13px; color: var(--muted); }
.kv:last-of-type { border-bottom: 0; }
.kv strong { color: var(--text); font-weight: 600; text-align: right; overflow-wrap: anywhere; }
pre {
  background: var(--bg-deep); border: 1px solid var(--line-soft); border-radius: 10px;
  padding: 11px; font-size: 12px; line-height: 1.45; max-height: 340px; overflow: auto;
  white-space: pre-wrap; word-break: break-word; margin: 10px 0 0; color: #b7c1cc;
}

/* modal */
.modal {
  position: fixed; inset: 0; z-index: 60; display: grid; place-items: center; padding: 18px;
  background: rgba(1, 4, 9, .72); backdrop-filter: blur(6px);
}
.modal-card { width: min(520px, 100%); padding: 18px; box-shadow: 0 24px 70px rgba(0, 0, 0, .55); }
.log-modal-card { width: min(860px, 100%); }
.log-modal-card pre { max-height: 62vh; }
.modal-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 4px; }
.modal-card input { margin-top: 12px; }
.err { color: var(--red); font-size: 12.5px; margin-top: 10px; white-space: pre-wrap; }

@media (max-width: 900px) {
  #view-home { min-height: 0; }
  .home-grid { grid-template-columns: 1fr; gap: 18px; }
  .power-col { padding-top: 0; }
  .settings-grid { grid-template-columns: 1fr; }
  .tab.on::after { display: none; }
}
@media (max-width: 680px) {
  .top { flex-wrap: wrap; padding: 10px 14px; gap: 8px 10px; }
  .brand-sub { display: none; }
  .tabs { order: 3; flex-basis: 100%; overflow-x: auto; padding-bottom: 2px; }
  .tab { padding: 8px 12px; }
  .top-right { gap: 7px; }
  .pill { padding: 6px 9px; font-size: 11.5px; }
  .shell { padding: 18px 14px 50px; }
  .power-wrap { width: 180px; height: 180px; }
  .power { width: 128px; height: 128px; }
  .power svg { width: 46px; height: 46px; }
  .stats { gap: 8px; }
  .stat { padding: 12px 6px; }
  .stat-val { font-size: 15px; }
  .srv-name { white-space: normal; }
  .group-actions { margin-left: 0; }
  .subrow { flex-direction: column; align-items: stretch; }
  .subactions .btn { flex: 1 1 auto; }
  .view-head { align-items: stretch; }
  .server-tools { justify-content: stretch; }
  .search { max-width: none; }
}
</style>
</head>
<body data-state="off">
<header class="top">
  <div class="brand">
    <img class="brand-mark" src="/icon.png" alt="SamXrayTV">
    <div>
      <div class="brand-name">SamXrayTV</div>
      <div class="brand-sub">VLESS · Tizen</div>
    </div>
  </div>
  <nav class="tabs" aria-label="Разделы">
    <button class="tab on" data-tab="home">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 10.5 12 3l9 7.5"/><path d="M5 9.5V21h14V9.5"/></svg>
      Главная
    </button>
    <button class="tab" data-tab="servers">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="6" rx="2"/><rect x="3" y="14" width="18" height="6" rx="2"/><path d="M7 7h.01M7 17h.01"/></svg>
      Серверы <span class="nav-badge" id="srvCount">0</span>
    </button>
    <button class="tab" data-tab="settings">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.9l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.9-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.9.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.9 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.9l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.9.3H9.9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.9-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.9v.1a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/></svg>
      Настройки
    </button>
  </nav>
  <div class="top-right">
    <div id="pill" class="pill"><span class="pill-dot"></span><span id="pillText">Disconnected</span></div>
    <button type="button" class="btn btn-ghost btn-sm" id="btnLogOpen" title="Журнал">Журнал</button>
    <button type="button" class="btn btn-primary btn-sm" id="btnAdd">+ Добавить</button>
  </div>
</header>

<main class="shell">
  <div id="banner" class="banner" hidden></div>

  <section id="view-home" class="view">
    <div class="home-grid">
      <div class="power-col">
        <div class="power-wrap">
          <div class="power-ring"></div>
          <button type="button" id="powerBtn" class="power" aria-label="Включить или выключить VPN">
            <svg viewBox="0 0 24 24"><path d="M12 3v9"/><path d="M6.6 6.6a8 8 0 1 0 10.8 0"/></svg>
          </button>
        </div>
        <div id="stateBig" class="state-big">Disconnected</div>
        <div id="stateHint" class="state-hint">Нажмите для подключения</div>
        <div class="power-actions">
          <button type="button" class="btn btn-ghost btn-sm" id="btnRefresh">↻ Refresh</button>
          <button type="button" class="btn btn-violet btn-sm" id="btnPing">Проверить IP</button>
        </div>
        <div id="ipLine" class="ip-line"></div>
      </div>

      <div class="home-main">
        <div id="serverCard" class="card server-pick" role="button" tabindex="0" aria-label="Выбрать сервер">
          <div class="pick-head"><span>Выберите сервер</span><span class="chev">›</span></div>
          <div class="pick-body">
            <div id="pickFlag" class="flag">🌐</div>
            <div class="pick-info">
              <div id="pickName" class="pick-name">—</div>
              <div id="pickProto" class="pick-proto"></div>
              <div id="pickAddr" class="pick-addr"></div>
            </div>
            <div id="pickAuto" class="auto-badge" hidden>Авто</div>
          </div>
        </div>

        <div class="stats">
          <div class="card stat">
            <div class="stat-ico up">↑</div>
            <div id="statUp" class="stat-val">0 B</div>
            <div class="stat-label">Отправлено</div>
          </div>
          <div class="card stat">
            <div class="stat-ico clock">◔</div>
            <div id="statTime" class="stat-val">—</div>
            <div class="stat-label">В сети</div>
          </div>
          <div class="card stat">
            <div class="stat-ico down">↓</div>
            <div id="statDown" class="stat-val">0 B</div>
            <div class="stat-label">Получено</div>
          </div>
        </div>

        <div id="subStrip" class="card sub-strip"></div>
        <div id="errBox" class="card err-card" hidden></div>
      </div>
    </div>
  </section>

  <section id="view-servers" class="view" hidden>
    <div class="view-head">
      <div>
        <h1>Серверы</h1>
        <div id="serversSummary" class="muted small">—</div>
      </div>
      <div class="server-tools">
        <div class="search">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>
          <input id="srvSearch" type="text" placeholder="Поиск по серверам и подпискам" autocomplete="off">
        </div>
        <button type="button" class="btn btn-ghost btn-sm btn-icon" id="btnRefresh2" title="Обновить" aria-label="Обновить">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>
        </button>
      </div>
    </div>
    <div id="serverGroups" class="groups"></div>
  </section>

  <section id="view-settings" class="view" hidden>
    <h1>Настройки</h1>
    <div class="muted small">Подписки, диагностика и журнал панели</div>
    <div class="settings-grid">
      <div class="card wide">
        <div class="card-title">Сохранённые подписки</div>
        <div class="muted small" style="margin-bottom:10px">Новую подписку добавьте кнопкой «+ Добавить» в шапке.</div>
        <div id="subList"></div>
      </div>

      <div class="card">
        <div class="card-title">Соединение</div>
        <div class="kv"><span>VPN</span><strong id="setVpn">—</strong></div>
        <div class="kv"><span>Сервер</span><strong id="setSrv">—</strong></div>
        <div class="kv"><span>Перехват iptables</span><strong id="setIpt">—</strong></div>
        <div class="kv"><span>Внешний IP</span><strong id="setIp">—</strong></div>
        <div class="row" style="margin-top:12px">
          <button type="button" class="btn btn-ghost btn-sm" id="btnIp2">Проверить IP</button>
        </div>
      </div>

      <div class="card">
        <div class="card-title">Сессия</div>
        <div class="muted small">Веб-панель SamXrayTV на порту 18080. Выход завершает только браузерную сессию — VPN продолжает работать.</div>
        <form method="post" action="/auth/logout" style="margin-top:14px">
          <button type="submit" class="btn btn-danger btn-sm">Выйти из панели</button>
        </form>
      </div>
    </div>
  </section>
</main>

<div id="modal" class="modal" hidden>
  <div class="modal-card card" role="dialog" aria-modal="true" aria-label="Новая подписка">
    <div class="modal-head">
      <div class="card-title" style="margin:0">Новая подписка</div>
      <button type="button" class="icon-btn" id="modalClose" aria-label="Закрыть">×</button>
    </div>
    <div class="muted small">Вставьте ссылку на подписку — панель скачает список VLESS-серверов.</div>
    <input id="modalUrl" type="url" placeholder="https://..." autocomplete="off">
    <div id="modalErr" class="err"></div>
    <div class="row" style="margin-top:14px">
      <button type="button" class="btn btn-primary" id="modalAdd">Загрузить</button>
      <button type="button" class="btn btn-ghost" id="modalCancel">Отмена</button>
    </div>
  </div>
</div>

<div id="logModal" class="modal" hidden>
  <div class="modal-card card log-modal-card" role="dialog" aria-modal="true" aria-label="Журнал">
    <div class="modal-head">
      <div class="card-title" style="margin:0">Журнал</div>
      <button type="button" class="icon-btn" id="logClose" aria-label="Закрыть">×</button>
    </div>
    <div class="muted small">Последние записи панели и Xray</div>
    <pre id="logBox">—</pre>
    <div class="row" style="margin-top:12px">
      <button type="button" class="btn btn-ghost btn-sm" id="btnLog">Обновить журнал</button>
    </div>
  </div>
</div>

<script>
(function () {
  'use strict';
  var S = null;
  var currentTab = 'home';
  var lastIp = '';
  var busy = false;
  var pings = {};
  var pingBusy = false;
  var pingFor = '';

  function $(id) { return document.getElementById(id); }
  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c];
    });
  }
  function fmtBytes(n) {
    n = Number(n) || 0;
    if (n < 1024) return n + ' B';
    var units = ['KB', 'MB', 'GB', 'TB'];
    var i = -1;
    do { n /= 1024; i++; } while (n >= 1024 && i < units.length - 1);
    return (n >= 100 ? n.toFixed(0) : n >= 10 ? n.toFixed(1) : n.toFixed(2)) + ' ' + units[i];
  }
  function fmtDur(sec) {
    sec = Math.max(0, Math.floor(Number(sec) || 0));
    var h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
    function p(v) { return v < 10 ? '0' + v : '' + v; }
    return p(h) + ':' + p(m) + ':' + p(s);
  }
  function fmtDate(ts) {
    if (!ts) return '';
    try { return new Date(ts * 1000).toLocaleDateString('ru-RU'); } catch (e) { return ''; }
  }
  function fmtDateTime(ts) {
    if (!ts) return '';
    try { return new Date(ts * 1000).toLocaleString('ru-RU'); } catch (e) { return ''; }
  }
  function flagOf(name) {
    var cps = Array.from(String(name || ''));
    for (var i = 0; i < cps.length - 1; i++) {
      var a = cps[i].codePointAt(0), b = cps[i + 1].codePointAt(0);
      if (a >= 0x1F1E6 && a <= 0x1F1FF && b >= 0x1F1E6 && b <= 0x1F1FF) return cps[i] + cps[i + 1];
    }
    return '🌐';
  }
  function cleanName(name) {
    var s = String(name || '');
    var cps = Array.from(s);
    if (cps.length >= 2) {
      var a = cps[0].codePointAt(0), b = cps[1].codePointAt(0);
      if (a >= 0x1F1E6 && a <= 0x1F1FF && b >= 0x1F1E6 && b <= 0x1F1FF) s = cps.slice(2).join('').replace(/^[\s\-–—·|]+/, '');
    }
    return s.trim() || String(name || '');
  }
  function protoChips(s) {
    if (!s) return '';
    var parts = [];
    parts.push('<span class="chip">VLESS</span>');
    parts.push('<span class="chip type">' + esc((s.type || 'tcp').toUpperCase()) + '</span>');
    if (s.security) parts.push('<span class="chip sec">' + esc(s.security.toUpperCase()) + '</span>');
    return parts.join('');
  }
  function protoText(s) {
    if (!s) return '';
    return 'VLESS · ' + (s.type || 'tcp').toUpperCase() + (s.security ? ' · ' + s.security.toUpperCase() : '');
  }
  function selectedServer() {
    if (!S || S.selected < 0 || !S.servers) return null;
    for (var i = 0; i < S.servers.length; i++) if (S.servers[i].index === S.selected) return S.servers[i];
    return null;
  }
  function serverLabel() {
    var s = selectedServer();
    return s ? cleanName(s.name) : 'Авто — лучший пинг';
  }
  function api(path, body) {
    var opt = { method: 'GET', headers: {} };
    if (body !== undefined) {
      opt.method = 'POST';
      opt.headers['Content-Type'] = 'application/json';
      opt.body = JSON.stringify(body);
    }
    return fetch(path, opt).then(function (r) { return r.json(); });
  }

  function showTab(name) {
    currentTab = name;
    var tabs = document.querySelectorAll('.tab');
    for (var i = 0; i < tabs.length; i++) tabs[i].classList.toggle('on', tabs[i].getAttribute('data-tab') === name);
    $('view-home').hidden = name !== 'home';
    $('view-servers').hidden = name !== 'servers';
    $('view-settings').hidden = name !== 'settings';
    if (name === 'servers' && S) renderServers();
    if (name === 'settings' && S) renderSettings();
  }

  function render(st) {
    S = st;
    var sig = (st.subURL || '') + '|' + ((st.servers || []).length) + '|' + (st.updatedAt || '');
    if (sig !== pingFor) { pings = {}; pingFor = sig; }
    var running = !!st.running;
    var waiting = !running && !!st.enabled;
    var mode = running ? 'on' : (waiting ? 'wait' : 'off');
    document.body.setAttribute('data-state', mode);

    var pill = $('pill');
    pill.className = 'pill ' + (running ? 'on' : (waiting ? 'wait' : ''));
    $('pillText').textContent = running ? 'Connected' : (waiting ? 'Connecting…' : 'Disconnected');
    $('stateBig').textContent = running ? 'Connected' : (waiting ? 'Connecting…' : 'Disconnected');
    $('stateHint').textContent = running ? 'VPN активен · ' + serverLabel()
      : (waiting ? 'Подключение к серверу…'
      : ((st.servers && st.servers.length) ? 'Нажмите для подключения' : 'Сначала добавьте подписку'));

    var power = $('powerBtn');
    power.disabled = busy || waiting || !(st.servers && st.servers.length) && !running && !st.enabled;
    power.title = running ? 'Выключить VPN' : 'Включить VPN';

    var sel = selectedServer();
    $('pickFlag').textContent = sel ? flagOf(sel.name) : (st.servers && st.servers.length ? '🚀' : '🌐');
    $('pickName').textContent = st.servers && st.servers.length ? serverLabel() : 'Подписка не загружена';
    $('pickProto').innerHTML = sel ? protoChips(sel) : (st.servers && st.servers.length ? '<span class="chip">АВТО</span><span class="chip type">BEST PING</span>' : '');
    $('pickAddr').textContent = sel ? (sel.address + ':' + sel.port) : (st.servers && st.servers.length ? 'лучший сервер по задержке' : 'Добавьте ссылку на подписку');
    $('pickAuto').hidden = !!sel || !(st.servers && st.servers.length);

    $('statUp').textContent = fmtBytes(st.upload || 0);
    $('statDown').textContent = fmtBytes(st.download || 0);
    var down = $('statDown');
    down.title = st.total ? ('Лимит трафика: ' + fmtBytes(st.total)) : '';
    $('statTime').textContent = running ? fmtDur(st.uptime) : '—';

    var strip = [];
    if (st.title) strip.push('<strong>' + esc(st.title) + '</strong>');
    strip.push('<span>серверов: ' + ((st.servers || []).length) + '</span>');
    if (st.expire) strip.push('<span>до ' + esc(fmtDate(st.expire)) + '</span>');
    if (st.updatedAt) strip.push('<span>обновлено ' + esc(fmtDateTime(st.updatedAt)) + '</span>');
    if (st.total) strip.push('<span>трафик ' + esc(fmtBytes((st.upload || 0) + (st.download || 0))) + ' / ' + esc(fmtBytes(st.total)) + '</span>');
    if (st.announce) strip.push('<div class="announce">' + esc(st.announce) + '</div>');
    $('subStrip').innerHTML = strip.length ? strip.join('') : '<span class="muted">Подписка не загружена</span>';

    var err = $('errBox');
    if (st.lastError) { err.hidden = false; err.textContent = st.lastError; } else { err.hidden = true; }

    var banner = $('banner');
    if (!(st.servers && st.servers.length)) {
      banner.hidden = false;
      banner.textContent = 'Подписка не загружена. Нажмите «+ Добавить» и вставьте ссылку на подписку VLESS.';
    } else if (st.lastError) {
      banner.hidden = false;
      banner.textContent = 'Ошибка: ' + st.lastError;
    } else {
      banner.hidden = true;
    }

    $('srvCount').textContent = String((st.servers || []).length);
    if (lastIp) { $('ipLine').textContent = 'Внешний IP: ' + lastIp; $('setIp').textContent = lastIp; }

    if (currentTab === 'servers') renderServers();
    if (currentTab === 'settings') renderSettings();
    renderHomeExtras(st);
  }

  function renderHomeExtras(st) {
    $('setVpn').textContent = st.running ? 'Connected' : (st.enabled ? 'Подключение…' : 'Disconnected');
    $('setSrv').textContent = serverLabel();
    $('setIpt').textContent = st.iptables ? 'включён' : 'выключен';
  }

  function subLabel(s) {
    var title = s.title || s.url;
    return title;
  }

  function renderSettings() {
    if (!S) return;
    var subs = S.subs || [];
    var list = $('subList');
    if (!subs.length) {
      list.innerHTML = '<div class="empty">Сохранённых подписок пока нет — добавьте первую выше.</div>';
    } else {
      list.innerHTML = subs.map(function (s, i) {
        var active = s.url === S.subURL;
        var parts = [];
        if (s.servers) parts.push('серверов: ' + s.servers);
        if (s.updatedAt) parts.push('обновлено ' + fmtDateTime(s.updatedAt));
        return '<div class="subrow">' +
          '<div class="subinfo">' +
            '<div class="subtitle">' + esc(subLabel(s)) + (active ? ' <span class="badge">активна</span>' : '') + '</div>' +
            '<div class="suburl">' + esc(s.url) + '</div>' +
            (parts.length ? '<div class="submeta">' + esc(parts.join(' · ')) + '</div>' : '') +
          '</div>' +
          '<div class="subactions">' +
            '<button type="button" class="btn btn-mini ' + (active ? 'btn-ghost' : 'btn-primary') + '" data-act="use" data-idx="' + i + '">' + (active ? 'Обновить' : 'Подключить') + '</button>' +
            '<button type="button" class="btn btn-mini btn-danger" data-act="delete" data-idx="' + i + '">' + 'Удалить' + '</button>' +
          '</div>' +
        '</div>';
      }).join('');
    }
    renderHomeExtras(S);
  }

  var ICON_REFRESH = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>';
  var ICON_PING = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4.9 18.5a9 9 0 1 1 14.2 0"/><path d="m12 14 4.2-5.2"/><circle cx="12" cy="14" r="1.6" fill="currentColor" stroke="none"/><path d="M5.2 13.8h1.2M18.8 13.8h-1.2M8 9.3l.9.9M16 9.3l-.9.9M12 7.2v1.3"/></svg>';
  var ICON_TRASH = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7h16"/><path d="M9.5 7V4.5h5V7"/><path d="M6.5 7l1 12.5h9l1-12.5"/><path d="M10.2 10.8v5.4M13.8 10.8v5.4"/></svg>';

  function latBadge(idx, order) {
    if (pingBusy) {
      var d = Math.round((order || 0) * 22);
      return '<span class="lat-dots" style="--d:' + d + 'ms" aria-label="Пинг…"><i></i><i></i><i></i></span>';
    }
    var v = pings[idx];
    if (v === undefined) return '';
    if (v < 0) return '<span class="lat bad" title="Нет ответа">timeout</span>';
    var cls = v < 120 ? 'ok' : (v < 350 ? 'mid' : 'bad');
    return '<span class="lat ' + cls + '">' + v + ' ms</span>';
  }

  function pingAll() {
    if (pingBusy) return;
    if (!S || !(S.servers && S.servers.length)) return;
    pingBusy = true;
    pings = {};
    renderServers();
    api('/api/ping', { index: -1 }).then(function (r) {
      pings = (r && r.pings) || {};
    }).catch(function () {
      pings = {};
    }).then(function () {
      pingBusy = false;
      if (currentTab === 'servers') renderServers();
    });
  }

  function renderServers() {
    if (!S) return;
    var q = ($('srvSearch').value || '').trim().toLowerCase();
    var subs = S.subs || [];
    var servers = S.servers || [];
    var activeURL = S.subURL || '';
    var activeTitle = S.title || '';
    if (activeURL && !activeTitle) {
      for (var k = 0; k < subs.length; k++) if (subs[k].url === activeURL) activeTitle = subs[k].title || '';
    }
    var groups = [];
    if (servers.length) {
      groups.push({ url: activeURL, title: activeTitle || 'Активная подписка', servers: servers, active: true, updatedAt: S.updatedAt });
    }
    for (var i = 0; i < subs.length; i++) {
      if (subs[i].url === activeURL) continue;
      groups.push({ url: subs[i].url, title: subs[i].title || subs[i].url, servers: [], active: false, updatedAt: subs[i].updatedAt, count: subs[i].servers || 0 });
    }

    var totalShown = 0;
    var html = [];
    for (var g = 0; g < groups.length; g++) {
      var grp = groups[g];
      var titleMatch = !q || grp.title.toLowerCase().indexOf(q) >= 0 || grp.url.toLowerCase().indexOf(q) >= 0;
      var rows = [];
      var rowOrder = 0;
      if (grp.active) {
        if (!q || 'авто'.indexOf(q) >= 0 || titleMatch) {
          var autoSel = S.selected < 0;
          rows.push(
            '<button type="button" class="srv-row' + (autoSel ? ' sel' : '') + '" data-srv="-1">' +
              '<span class="flag sm">🚀</span>' +
              '<span class="srv-main"><span class="srv-name">Авто — лучший пинг</span>' +
              '<span class="srv-meta"><span>Выбирает лучший сервер подписки</span></span></span>' +
              (autoSel ? '<span class="srv-check">✓</span>' : '<span class="srv-arrow">›</span>') +
            '</button>'
          );
        }
        for (var s = 0; s < grp.servers.length; s++) {
          var srv = grp.servers[s];
          var hay = (srv.name + ' ' + srv.address + ' ' + (srv.type || '') + ' ' + (srv.security || '')).toLowerCase();
          if (q && hay.indexOf(q) < 0 && !titleMatch) continue;
          var isSel = S.selected === srv.index;
          rows.push(
            '<button type="button" class="srv-row' + (isSel ? ' sel' : '') + '" data-srv="' + srv.index + '">' +
              '<span class="flag sm">' + esc(flagOf(srv.name)) + '</span>' +
              '<span class="srv-main">' +
                '<span class="srv-name">' + esc(cleanName(srv.name)) + '</span>' +
                '<span class="srv-meta"><span class="chip">VLESS</span><span class="chip type">' + esc((srv.type || 'tcp').toUpperCase()) + '</span>' +
                (srv.security ? '<span class="chip sec">' + esc(srv.security.toUpperCase()) + '</span>' : '') +
                '<span class="mono">' + esc(srv.address) + ':' + srv.port + '</span></span>' +
              '</span>' +
              latBadge(srv.index, rowOrder++) +
              (isSel ? '<span class="srv-check">✓</span>' : '<span class="srv-arrow">›</span>') +
            '</button>'
          );
        }
      } else {
        if (q && !titleMatch) continue;
        rows.push('<div class="srv-row inactive">Подключите подписку, чтобы увидеть ' + (grp.count ? (grp.count + ' серверов') : 'её серверы') + '.</div>');
      }
      var visibleRows = grp.active ? rows.length > 0 : !!q === false || titleMatch;
      if (grp.active && rows.length === 0) continue;
      if (!grp.active && q && !titleMatch) continue;
      totalShown += grp.active ? rows.filter(function (r) { return r.indexOf('data-srv=') >= 0; }).length : (grp.count || 0);
      var meta = [];
      meta.push(grp.url);
      if (grp.active) meta.push((grp.servers || []).length + ' серверов');
      else if (grp.count) meta.push(grp.count + ' серверов');
      if (grp.updatedAt) meta.push('обновлено ' + fmtDateTime(grp.updatedAt));
      var actions = '';
      if (grp.active) {
        actions = '<button type="button" class="btn btn-ghost btn-mini btn-icon' + (pingBusy ? ' spinning' : '') + '" data-gact="refresh" data-url="' + esc(grp.url) + '" title="Обновить" aria-label="Обновить">' + ICON_REFRESH + '</button>' +
                  '<button type="button" class="btn btn-violet btn-mini btn-icon" data-gact="ping" data-url="' + esc(grp.url) + '" title="Пинг" aria-label="Пинг" ' + (pingBusy ? 'disabled' : '') + '>' + ICON_PING + '</button>' +
                  '<button type="button" class="btn btn-danger btn-mini btn-icon" data-gact="delete" data-url="' + esc(grp.url) + '" title="Удалить" aria-label="Удалить">' + ICON_TRASH + '</button>';
      } else {
        actions = '<button type="button" class="btn btn-primary btn-mini" data-gact="use" data-url="' + esc(grp.url) + '">Подключить</button>' +
                  '<button type="button" class="btn btn-danger btn-mini btn-icon" data-gact="delete" data-url="' + esc(grp.url) + '" title="Удалить" aria-label="Удалить">' + ICON_TRASH + '</button>';
      }
      html.push(
        '<div class="group' + (grp.active ? ' active' : '') + '">' +
          '<div class="group-head">' +
            '<div class="group-title-wrap"><span class="group-dot"></span><div>' +
              '<div class="group-title">' + esc(grp.title) + (grp.active ? ' <span class="badge">активна</span>' : '') + '</div>' +
              '<div class="group-sub">' + esc(meta.filter(Boolean).join(' · ')) + '</div>' +
            '</div></div>' +
            '<div class="group-actions">' + actions + '</div>' +
          '</div>' +
          '<div class="srv-list">' + rows.join('') + '</div>' +
        '</div>'
      );
    }
    if (!html.length) html.push('<div class="card empty">' + (q ? 'Ничего не найдено по запросу «' + esc(q) + '»' : 'Подписок пока нет — нажмите «+ Добавить».') + '</div>');
    $('serverGroups').innerHTML = html.join('');
    $('serversSummary').textContent = 'Серверов: ' + servers.length + ' · подписок: ' + Math.max(1, groups.length) + (q ? ' · найдено: ' + totalShown : '');
  }

  function loadSub(url, onDone) {
    var u = String(url || '').trim();
    if (!u) return;
    var modalAdd = $('modalAdd');
    modalAdd.disabled = true; modalAdd.textContent = 'Загрузка…';
    $('modalErr').textContent = '';
    api('/api/sub', { url: u }).then(function (r) {
      render(r);
      if (r && r.lastError) {
        $('modalErr').textContent = r.lastError;
        if (onDone) onDone(false);
      } else {
        if (onDone) onDone(true);
        loadLog();
      }
    }).catch(function (e) {
      $('modalErr').textContent = 'Ошибка запроса: ' + e;
      if (onDone) onDone(false);
    }).then(function () {
      modalAdd.disabled = false; modalAdd.textContent = 'Загрузить';
    });
  }

  function deleteSub(url) {
    if (!confirm('Удалить подписку?\n' + url)) return;
    api('/api/sub/delete', { url: url }).then(function (r) {
      if (r && r.error) { alert('Ошибка: ' + r.error); return; }
      render(r);
      loadLog();
    });
  }

  function selectServer(idx) {
    api('/api/select', { selected: idx }).then(function (r) {
      render(r);
      loadLog();
    });
  }

  function toggleVPN() {
    if (!S || busy) return;
    var on = !(S.running || S.enabled);
    busy = true;
    $('powerBtn').disabled = true;
    api('/api/toggle', { enabled: on }).then(function (r) {
      busy = false;
      render(r);
      loadLog();
    }).catch(function (e) {
      busy = false;
      if (S) render(S);
    });
  }

  function checkIP() {
    $('ipLine').textContent = 'проверка…';
    $('setIp').textContent = 'проверка…';
    $('btnPing').disabled = true;
    $('btnIp2').disabled = true;
    api('/api/ip').then(function (r) {
      if (r && r.ip) {
        lastIp = r.ip;
        $('ipLine').textContent = 'Внешний IP: ' + r.ip;
        $('setIp').textContent = r.ip;
      } else {
        $('ipLine').textContent = 'Ошибка: ' + ((r && r.error) || 'неизвестно');
        $('setIp').textContent = 'ошибка';
      }
    }).catch(function () {
      $('ipLine').textContent = 'Ошибка проверки IP';
      $('setIp').textContent = 'ошибка';
    }).then(function () {
      $('btnPing').disabled = false;
      $('btnIp2').disabled = false;
    });
  }

  function loadLog() {
    api('/api/log').then(function (r) {
      var app = (r && r.app) ? r.app.slice().reverse().slice(0, 80).reverse() : [];
      var xray = (r && r.xray) ? r.xray : [];
      var lines = app.concat([''], ['— Xray —'], xray);
      $('logBox').textContent = lines.join('\n') || '—';
    }).catch(function () {});
  }

  function refresh() {
    return api('/api/status').then(function (st) {
      render(st);
    }).catch(function () {
      $('stateBig').textContent = 'Нет связи';
      $('stateHint').textContent = 'панель не отвечает';
      document.body.setAttribute('data-state', 'off');
      $('pill').className = 'pill';
      $('pillText').textContent = 'Offline';
    });
  }

  /* wiring */
  var tabs = document.querySelectorAll('.tab');
  for (var t = 0; t < tabs.length; t++) {
    tabs[t].addEventListener('click', function () { showTab(this.getAttribute('data-tab')); });
  }
  $('btnAdd').addEventListener('click', function () {
    $('modal').hidden = false;
    $('modalErr').textContent = '';
    var inp = $('modalUrl');
    inp.value = '';
    setTimeout(function () { inp.focus(); }, 30);
  });
  $('modalClose').addEventListener('click', function () { $('modal').hidden = true; });
  $('modalCancel').addEventListener('click', function () { $('modal').hidden = true; });
  $('modal').addEventListener('click', function (ev) { if (ev.target === this) this.hidden = true; });
  $('modalAdd').addEventListener('click', function () {
    loadSub($('modalUrl').value, function (ok) {
      if (ok) { $('modal').hidden = true; $('modalUrl').value = ''; }
    });
  });
  $('modalUrl').addEventListener('keydown', function (ev) { if (ev.key === 'Enter') $('modalAdd').click(); });
  $('btnLogOpen').addEventListener('click', function () {
    $('logModal').hidden = false;
    $('logBox').textContent = 'загрузка…';
    loadLog();
  });
  $('logClose').addEventListener('click', function () { $('logModal').hidden = true; });
  $('logModal').addEventListener('click', function (ev) { if (ev.target === this) this.hidden = true; });
  document.addEventListener('keydown', function (ev) {
    if (ev.key === 'Escape') { $('modal').hidden = true; $('logModal').hidden = true; }
  });

  $('powerBtn').addEventListener('click', toggleVPN);
  $('btnRefresh').addEventListener('click', function () { refresh(); });
  $('btnRefresh2').addEventListener('click', function () { refresh(); });
  $('btnPing').addEventListener('click', checkIP);
  $('btnIp2').addEventListener('click', checkIP);
  $('btnLog').addEventListener('click', loadLog);
  $('serverCard').addEventListener('click', function () { showTab('servers'); });
  $('serverCard').addEventListener('keydown', function (ev) { if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); showTab('servers'); } });
  $('srvSearch').addEventListener('input', function () { renderServers(); });

  $('serverGroups').addEventListener('click', function (ev) {
    var gb = ev.target.closest('button[data-gact]');
    if (gb) {
      var act = gb.getAttribute('data-gact');
      var url = gb.getAttribute('data-url');
      if (act === 'use' || act === 'refresh') loadSub(url);
      else if (act === 'ping') pingAll();
      else if (act === 'delete') deleteSub(url);
      return;
    }
    var row = ev.target.closest('.srv-row[data-srv]');
    if (!row) return;
    var idx = parseInt(row.getAttribute('data-srv'), 10);
    if (!isNaN(idx)) selectServer(idx);
  });

  $('subList').addEventListener('click', function (ev) {
    var b = ev.target.closest('button[data-act]');
    if (!b) return;
    var idx = parseInt(b.getAttribute('data-idx'), 10);
    var subs = (S && S.subs) ? S.subs : [];
    if (!subs[idx]) return;
    if (b.getAttribute('data-act') === 'use') loadSub(subs[idx].url);
    else deleteSub(subs[idx].url);
  });

  refresh();
  setInterval(function () { if (!document.hidden) refresh(); }, 5000);
})();
</script>
</body>
</html>
`
