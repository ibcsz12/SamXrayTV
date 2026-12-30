package main

import (
	"context"
	"crypto/sha1"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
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
	Protocol string `json:"protocol"`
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
	PingMode  string       `json:"pingMode"`
	SplitEnabled bool     `json:"splitEnabled"`
	SplitDomains []string `json:"splitDomains"`
	SplitIPs     []string `json:"splitIPs"`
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
		PingMode:  normalizePingMode(a.state.PingMode),
		SplitEnabled: a.state.SplitEnabled,
		SplitDomains: append([]string{}, a.state.SplitDomains...),
		SplitIPs:     append([]string{}, a.state.SplitIPs...),
		Subs:      append([]SavedSub{}, a.state.Subs...),
	}
	if a.inst != nil && a.startedAt > 0 {
		if up := time.Now().Unix() - a.startedAt; up > 0 {
			st.Uptime = up
		}
	}
	for i, s := range a.meta.Servers {
		st.Servers = append(st.Servers, serverView{
			Index: i, Tag: s.Tag, Name: s.Name, Protocol: s.Protocol, Address: s.Address,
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

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Max-Age", "600")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) routes() http.Handler {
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
	mux.HandleFunc("/api/speed", a.withAuth(a.handleSpeed))
	mux.HandleFunc("/api/sub", a.withAuth(a.handleSub))
	mux.HandleFunc("/api/manual", a.withAuth(a.handleManual))
	mux.HandleFunc("/api/sub/delete", a.withAuth(a.handleSubDelete))
	mux.HandleFunc("/api/select", a.withAuth(a.handleSelect))
	mux.HandleFunc("/api/toggle", a.withAuth(a.handleToggle))
	mux.HandleFunc("/api/ip", a.withAuth(a.handleIP))
	mux.HandleFunc("/api/ping", a.withAuth(a.handlePing))
	mux.HandleFunc("/api/pingmode", a.withAuth(a.handlePingMode))
	mux.HandleFunc("/api/split", a.withAuth(a.handleSplit))
	mux.HandleFunc("/api/qr", a.withAuth(a.handleQR))
	mux.HandleFunc("/api/log", a.withAuth(a.handleLog))
	return withCORS(mux)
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
	isManual := strings.HasPrefix(subURL, "manual://")
	if !isManual && !strings.HasPrefix(subURL, "http://") && !strings.HasPrefix(subURL, "https://") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ссылка должна начинаться с http:// или https://"})
		return
	}

	a.mu.Lock()
	var meta *SubMeta
	var err error
	if isManual {
		a.log.Logf("загрузка ручной подписки: %s", subURL)
		meta, err = loadManualMeta(a.dir, subURL)
	} else {
		a.log.Logf("загрузка подписки: %s", subURL)
		meta, err = fetchSubscription(subURL)
	}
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

func manualPath(dir, subURL string) string {
	id := strings.TrimPrefix(subURL, "manual://")
	var b strings.Builder
	for _, c := range id {
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return filepath.Join(dir, "manual-"+b.String()+".json")
}

func loadManualMeta(dir, subURL string) (*SubMeta, error) {
	p := manualPath(dir, subURL)
	if p == "" {
		return nil, errors.New("некорректная ручная подписка")
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, errors.New("ручная подписка не найдена")
	}
	var meta SubMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, errors.New("ручная подписка повреждена")
	}
	if len(meta.Servers) == 0 {
		return nil, errors.New("в ручной подписке нет серверов")
	}
	meta.URL = subURL
	return &meta, nil
}

func (a *App) handleManual(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	var req struct {
		Links string `json:"links"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<18)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	meta, err := parseManualLinks(req.Links, req.Name)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sum := sha1.Sum([]byte(req.Links))
	id := "manual://" + hex.EncodeToString(sum[:6])
	p := manualPath(a.dir, id)
	if p == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "некорректная ручная подписка"})
		return
	}
	meta.URL = id

	a.mu.Lock()
	if err := writeJSONFile(p, meta); err != nil {
		a.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "не удалось сохранить: " + err.Error()})
		return
	}
	a.log.Logf("ручная подписка: %q, серверов=%d", meta.Title, len(meta.Servers))
	wasRunning := a.inst != nil
	a.meta = *meta
	a.state.SubURL = id
	a.rememberSubLocked(id, meta.Title, meta.UpdatedAt, len(meta.Servers))
	if a.state.Selected >= len(meta.Servers) {
		a.state.Selected = -1
	}
	a.saveMetaLocked()
	if wasRunning {
		a.stopVPNLocked()
		if err := a.startVPNLocked(); err != nil {
			a.lastErr = err.Error()
			a.state.Enabled = false
			a.saveStateLocked()
			a.log.Logf("перезапуск после ручной подписки: %v", err)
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
	if strings.HasPrefix(target, "manual://") {
		if p := manualPath(a.dir, target); p != "" {
			_ = os.Remove(p)
		}
	}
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
		Index  int  `json:"index"`
		Stream bool `json:"stream"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<14)).Decode(&req)
	a.mu.Lock()
	servers := append([]Server(nil), a.meta.Servers...)
	mode := normalizePingMode(a.state.PingMode)
	a.mu.Unlock()
	indexes := make([]int, 0, len(servers))
	if req.Index >= 0 && req.Index < len(servers) {
		indexes = append(indexes, req.Index)
	} else if req.Index < 0 {
		for i := range servers {
			indexes = append(indexes, i)
		}
	}
	if req.Stream {
		a.handlePingStream(w, servers, indexes, mode)
		return
	}
	var res map[string]int64
	if mode == "proxy" {
		res = pingServersViaProxy(servers, indexes, nil)
	} else {
		res = pingServersTCP(servers, indexes, nil)
	}
	writeJSON(w, http.StatusOK, map[string]any{"pings": res, "mode": mode})
}

// handlePingStream writes one NDJSON object per server as soon as its probe
// finishes, so the panel can paint each latency without waiting for the rest.
func (a *App) handlePingStream(w http.ResponseWriter, servers []Server, indexes []int, mode string) {
	fl, ok := w.(http.Flusher)
	if !ok {
		var res map[string]int64
		if mode == "proxy" {
			res = pingServersViaProxy(servers, indexes, nil)
		} else {
			res = pingServersTCP(servers, indexes, nil)
		}
		writeJSON(w, http.StatusOK, map[string]any{"pings": res, "mode": mode})
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	var mu sync.Mutex
	enc := json.NewEncoder(w)
	emit := func(idx int, ms int64) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(map[string]any{"i": idx, "ms": ms})
		fl.Flush()
	}
	if mode == "proxy" {
		pingServersViaProxy(servers, indexes, emit)
	} else {
		pingServersTCP(servers, indexes, emit)
	}
	mu.Lock()
	_ = enc.Encode(map[string]any{"done": true})
	fl.Flush()
	mu.Unlock()
}

func (a *App) handlePingMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	var req struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	mode := normalizePingMode(req.Mode)
	a.mu.Lock()
	a.state.PingMode = mode
	a.saveStateLocked()
	a.log.Logf("режим пинга: %s", mode)
	st := a.statusLocked()
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, st)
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
.lat-dots i { width: 4px; height: 4px; border-radius: 50%; background: var(--accent-2); display: block; opacity: .35; animation: dotJump 2.65s infinite; animation-delay: var(--d, 0ms); }
.lat-dots i:nth-child(2) { animation-delay: calc(var(--d, 0ms) + 550ms); }
.lat-dots i:nth-child(3) { animation-delay: calc(var(--d, 0ms) + 1100ms); }
@keyframes latIn { to { opacity: 1; } }
@keyframes dotJump {
  0% { transform: translateY(0); opacity: .35; }
  8% { transform: translateY(-5px); opacity: 1; }
  16% { transform: translateY(0); opacity: .35; }
  21%, 100% { transform: translateY(0); opacity: .35; }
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
.search svg { position: absolute; left: 14px; top: 50%; width: 16px; height: 16px; transform: translateY(-50%); color: var(--dim); pointer-events: none; }
.search input[type="text"] { width: 100%; padding: 10px 14px 10px 42px; }
input[type="url"], input[type="text"], input:not([type]) {
  width: 100%; background: var(--bg-deep); color: var(--text);
  border: 1px solid var(--line); border-radius: 10px; padding: 11px 13px; font-size: 14px; outline: none;
  transition: border-color .15s, box-shadow .15s;
}
input:focus { border-color: var(--accent); box-shadow: 0 0 0 3px rgba(56, 139, 253, .16); }
input::placeholder, textarea::placeholder { color: var(--dim); }
textarea { width: 100%; box-sizing: border-box; margin-top: 12px; background: var(--bg-deep); color: var(--text); border: 1px solid var(--line); border-radius: 9px; padding: 10px 12px; font: 13px/1.45 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; outline: none; resize: vertical; min-height: 120px; }
textarea:focus { border-color: var(--accent); box-shadow: 0 0 0 3px rgba(56, 139, 253, .16); }
.modal-tabs { display: flex; gap: 6px; margin: 12px 0 10px; border-bottom: 1px solid var(--line-soft); }
.modal-tab { background: transparent; border: 0; color: var(--muted); font-size: 13px; font-weight: 600; padding: 8px 12px; cursor: pointer; border-bottom: 2px solid transparent; margin-bottom: -1px; }
.modal-tab.on { color: var(--accent-2); border-bottom-color: var(--accent); }
.modal-tab:hover { color: var(--text); }
select { background: var(--bg-deep); color: var(--text); border: 1px solid var(--line); border-radius: 9px; padding: 9px 12px; font: inherit; font-size: 14px; outline: none; cursor: pointer; min-width: 160px; }
select:focus { border-color: var(--accent); box-shadow: 0 0 0 3px rgba(56, 139, 253, .16); }
.lang-row { display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; }
.lang-row .lang-info { min-width: 0; flex: 1 1 240px; }
.groups { display: flex; flex-direction: column; gap: 18px; }
.group { border: 1px solid var(--line); border-radius: var(--radius); overflow: hidden; background: rgba(13, 17, 23, .35); }
.group-head {
  display: flex; align-items: center; gap: 12px; flex-wrap: wrap;
  padding: 13px 16px; background: rgba(22, 27, 34, .85); border-bottom: 1px solid var(--line-soft);
}
.group-toggle {
  display: inline-flex; align-items: center; justify-content: center;
  width: 28px; height: 28px; margin: -4px 0 -4px -6px; padding: 0;
  background: transparent; border: 0; border-radius: 7px; color: var(--muted);
  cursor: pointer; flex: 0 0 auto; transition: color .12s, background .12s;
}
.group-toggle:hover { color: var(--text); background: rgba(255, 255, 255, .06); }
.group-toggle:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
.group-toggle svg { width: 17px; height: 17px; transition: transform .18s ease; }
.group-toggle[aria-expanded="false"] svg { transform: rotate(-90deg); }
.srv-list { overflow: hidden; }
.group-title-wrap { display: flex; align-items: center; gap: 10px; min-width: 0; flex: 1 1 220px; cursor: pointer; }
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
.subactions { display: flex; gap: 8px; flex: 0 0 auto; flex-wrap: wrap; justify-content: flex-end; }
.split-fields { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; margin-top: 12px; }
.split-fields label { display: block; font-size: 12.5px; color: var(--muted); }
.split-fields textarea { min-height: 96px; margin-top: 6px; }
.split-msg { font-size: 12.5px; color: var(--muted); }
.qr-box { display: flex; flex-direction: column; align-items: center; gap: 12px; margin-top: 12px; }
.qr-box img { width: 280px; height: 280px; max-width: 100%; background: #fff; border-radius: 12px; padding: 10px; }
.qr-url { font-size: 12px; color: var(--dim); overflow-wrap: anywhere; text-align: center; }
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
  <nav class="tabs" aria-label="Разделы" data-i18n-aria="nav_sections">
    <button class="tab on" data-tab="home">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 10.5 12 3l9 7.5"/><path d="M5 9.5V21h14V9.5"/></svg>
      <span data-i18n="tab_home">Главная</span>
    </button>
    <button class="tab" data-tab="servers">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="6" rx="2"/><rect x="3" y="14" width="18" height="6" rx="2"/><path d="M7 7h.01M7 17h.01"/></svg>
      <span data-i18n="tab_servers">Серверы</span> <span class="nav-badge" id="srvCount">0</span>
    </button>
    <button class="tab" data-tab="settings">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.9l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.9-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.9.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.9 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.9l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.9.3H9.9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.9-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.9v.1a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/></svg>
      <span data-i18n="tab_settings">Настройки</span>
    </button>
  </nav>
  <div class="top-right">
    <div id="pill" class="pill"><span class="pill-dot"></span><span id="pillText">Disconnected</span></div>
    <button type="button" class="btn btn-ghost btn-sm" id="btnLogOpen" title="Журнал" data-i18n="btn_log" data-i18n-title="btn_log">Журнал</button>
    <button type="button" class="btn btn-primary btn-sm" id="btnAdd" data-i18n="btn_add">+ Добавить</button>
  </div>
</header>

<main class="shell">
  <div id="banner" class="banner" hidden></div>

  <section id="view-home" class="view">
    <div class="home-grid">
      <div class="power-col">
        <div class="power-wrap">
          <div class="power-ring"></div>
          <button type="button" id="powerBtn" class="power" aria-label="Включить или выключить VPN" data-i18n-aria="power_aria">
            <svg viewBox="0 0 24 24"><path d="M12 3v9"/><path d="M6.6 6.6a8 8 0 1 0 10.8 0"/></svg>
          </button>
        </div>
        <div id="stateBig" class="state-big">Disconnected</div>
        <div id="stateHint" class="state-hint">Нажмите для подключения</div>
        <div class="power-actions">
          <button type="button" class="btn btn-ghost btn-sm" id="btnRefresh"><span data-i18n="btn_refresh">↻ Refresh</span></button>
          <button type="button" class="btn btn-violet btn-sm" id="btnPing" data-i18n="btn_check_ip">Проверить IP</button>
        </div>
        <div id="ipLine" class="ip-line"></div>
      </div>

      <div class="home-main">
        <div id="serverCard" class="card server-pick" role="button" tabindex="0" aria-label="Выбрать сервер" data-i18n-aria="pick_head">
          <div class="pick-head"><span data-i18n="pick_head">Выберите сервер</span><span class="chev">›</span></div>
          <div class="pick-body">
            <div id="pickFlag" class="flag">🌐</div>
            <div class="pick-info">
              <div id="pickName" class="pick-name">—</div>
              <div id="pickProto" class="pick-proto"></div>
              <div id="pickAddr" class="pick-addr"></div>
            </div>
            <div id="pickAuto" class="auto-badge" hidden data-i18n="pick_auto_badge">Авто</div>
          </div>
        </div>

        <div class="stats">
          <div class="card stat">
            <div class="stat-ico up">↑</div>
            <div id="statUp" class="stat-val">—</div>
            <div class="stat-label" data-i18n="stat_up">Отправлено</div>
          </div>
          <div class="card stat">
            <div class="stat-ico clock">◔</div>
            <div id="statTime" class="stat-val">—</div>
            <div class="stat-label" data-i18n="stat_time">В сети</div>
          </div>
          <div class="card stat">
            <div class="stat-ico down">↓</div>
            <div id="statDown" class="stat-val">—</div>
            <div class="stat-label" data-i18n="stat_down">Получено</div>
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
        <h1 data-i18n="tab_servers">Серверы</h1>
        <div id="serversSummary" class="muted small">—</div>
      </div>
      <div class="server-tools">
        <div class="search">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>
          <input id="srvSearch" type="text" placeholder="Поиск по серверам и подпискам" autocomplete="off" data-i18n-placeholder="search_placeholder">
        </div>
        <button type="button" class="btn btn-ghost btn-sm btn-icon" id="btnRefresh2" title="Обновить" aria-label="Обновить" data-i18n-title="title_refresh" data-i18n-aria="title_refresh">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>
        </button>
      </div>
    </div>
    <div id="serverGroups" class="groups"></div>
  </section>

  <section id="view-settings" class="view" hidden>
    <h1 data-i18n="tab_settings">Настройки</h1>
    <div class="muted small" data-i18n="settings_subtitle">Подписки, диагностика и журнал панели</div>
    <div class="settings-grid">
      <div class="card wide">
        <div class="card-title" data-i18n="settings_saved_subs">Сохранённые подписки</div>
        <div class="muted small" style="margin-bottom:10px" data-i18n="settings_add_hint">Новую подписку добавьте кнопкой «+ Добавить» в шапке.</div>
        <div id="subList"></div>
      </div>

      <div class="card wide">
        <div class="lang-row">
          <div class="lang-info">
            <div class="card-title" data-i18n="settings_lang_title">Язык интерфейса</div>
            <div class="muted small" data-i18n="settings_lang_desc">Выберите язык веб-панели. По умолчанию — русский.</div>
          </div>
          <select id="langSel" aria-label="Язык интерфейса">
            <option value="ru">Русский</option>
            <option value="es">Español</option>
            <option value="en">English</option>
          </select>
        </div>
      </div>

      <div class="card wide">
        <div class="lang-row">
          <div class="lang-info">
            <div class="card-title" data-i18n="settings_ping_title">Пинг</div>
            <div class="muted small" data-i18n="settings_ping_desc">TCP — прямое TCP-подключение к серверу. Через прокси (GET) — два запроса на https://www.gstatic.com/generate_204 через каждый сервер, учитывается лучший результат; keep-alive выключен (режим double, как в Happ).</div>
          </div>
          <select id="pingModeSel" aria-label="Режим пинга" data-i18n-aria="settings_ping_title">
            <option value="proxy" data-i18n="ping_mode_proxy" selected>Через прокси (GET)</option>
            <option value="tcp" data-i18n="ping_mode_tcp">TCP</option>
          </select>
        </div>
      </div>

      <div class="card wide">
        <div class="lang-row">
          <div class="lang-info">
            <div class="card-title" data-i18n="settings_split_title">Split tunnel</div>
            <div class="muted small" data-i18n="settings_split_desc">Домены и IP-адреса, которые идут напрямую, минуя VPN. Домены резолвятся в IP и обновляются каждые 5 минут; применяется при включённом VPN.</div>
          </div>
          <label class="row" style="gap:8px;flex-wrap:nowrap">
            <input type="checkbox" id="splitEnabled" style="width:auto;margin:0">
            <span class="small" data-i18n="settings_split_enable">Включить</span>
          </label>
        </div>
        <div class="split-fields">
          <label><span data-i18n="settings_split_domains">Домены (по одному на строку)</span>
            <textarea id="splitDomains" rows="4" placeholder="youtube.com&#10;netflix.com&#10;*.example.com" spellcheck="false" data-i18n-placeholder="settings_split_domains_ph"></textarea>
          </label>
          <label><span data-i18n="settings_split_ips">IP-адреса и подсети (CIDR)</span>
            <textarea id="splitIPs" rows="4" placeholder="203.0.113.7&#10;198.51.100.0/24" spellcheck="false" data-i18n-placeholder="settings_split_ips_ph"></textarea>
          </label>
        </div>
        <div class="row" style="margin-top:10px">
          <button type="button" class="btn btn-primary btn-sm" id="splitSave" data-i18n="btn_save">Сохранить</button>
          <span class="split-msg" id="splitMsg"></span>
        </div>
      </div>

      <div class="card">
        <div class="card-title" data-i18n="settings_connection">Соединение</div>
        <div class="kv"><span>VPN</span><strong id="setVpn">—</strong></div>
        <div class="kv"><span data-i18n="kv_server">Сервер</span><strong id="setSrv">—</strong></div>
        <div class="kv"><span data-i18n="kv_iptables">Перехват iptables</span><strong id="setIpt">—</strong></div>
        <div class="kv"><span data-i18n="kv_external_ip">Внешний IP</span><strong id="setIp">—</strong></div>
        <div class="row" style="margin-top:12px">
          <button type="button" class="btn btn-ghost btn-sm" id="btnIp2" data-i18n="btn_check_ip">Проверить IP</button>
        </div>
      </div>

      <div class="card">
        <div class="card-title" data-i18n="settings_session">Сессия</div>
        <div class="muted small" data-i18n="settings_session_desc">Веб-панель SamXrayTV на порту 18080. Выход завершает только браузерную сессию — VPN продолжает работать.</div>
        <form method="post" action="/auth/logout" style="margin-top:14px">
          <button type="submit" class="btn btn-danger btn-sm" data-i18n="settings_logout">Выйти из панели</button>
        </form>
      </div>
    </div>
  </section>
</main>

<div id="modal" class="modal" hidden>
  <div class="modal-card card" role="dialog" aria-modal="true" aria-label="Новая подписка" data-i18n-aria="modal_new_sub">
    <div class="modal-head">
      <div class="card-title" style="margin:0" data-i18n="modal_new_sub">Новая подписка</div>
      <button type="button" class="icon-btn" id="modalClose" aria-label="Закрыть" data-i18n-aria="modal_close">×</button>
    </div>
    <div class="modal-tabs" role="tablist">
      <button type="button" class="modal-tab on" id="mTabSub" data-mtab="sub" data-i18n="modal_tab_sub">Подписка</button>
      <button type="button" class="modal-tab" id="mTabManual" data-mtab="manual" data-i18n="modal_tab_manual">Вручную</button>
    </div>
    <div id="mPaneSub">
      <div class="muted small" data-i18n="modal_sub_desc">Вставьте ссылку на подписку — панель скачает список серверов.</div>
      <input id="modalUrl" type="url" placeholder="https://..." autocomplete="off">
    </div>
    <div id="mPaneManual" hidden>
      <div class="muted small" data-i18n="modal_manual_desc">Вставьте прокси или конфиги по одной ссылке на строку: vless://, vmess://, trojan://, ss://, socks5://, http:// (порт обязателен).</div>
      <textarea id="modalLinks" rows="6" placeholder="socks5://192.168.0.152:10808#Test SOCKS5&#10;http://192.168.0.152:10809#Test HTTP" spellcheck="false"></textarea>
    </div>
    <div id="modalErr" class="err"></div>
    <div class="row" style="margin-top:14px">
      <button type="button" class="btn btn-primary" id="modalAdd" data-i18n="modal_load">Загрузить</button>
      <button type="button" class="btn btn-ghost" id="modalQr" data-i18n="btn_qr">QR</button>
      <button type="button" class="btn btn-ghost" id="modalCancel" data-i18n="modal_cancel">Отмена</button>
    </div>
  </div>
</div>

<div id="qrModal" class="modal" hidden>
  <div class="modal-card card" role="dialog" aria-modal="true" aria-label="QR" data-i18n-aria="qr_title">
    <div class="modal-head">
      <div class="card-title" style="margin:0" data-i18n="qr_title">QR-код подписки</div>
      <button type="button" class="icon-btn" id="qrClose" aria-label="Закрыть" data-i18n-aria="modal_close">×</button>
    </div>
    <div class="muted small" data-i18n="qr_desc">Отсканируйте камерой телефона или в приложении-клиенте.</div>
    <div class="qr-box">
      <img id="qrImg" alt="QR">
      <div class="qr-url" id="qrUrl"></div>
    </div>
  </div>
</div>

<div id="logModal" class="modal" hidden>
  <div class="modal-card card log-modal-card" role="dialog" aria-modal="true" aria-label="Журнал" data-i18n-aria="log_title">
    <div class="modal-head">
      <div class="card-title" style="margin:0" data-i18n="log_title">Журнал</div>
      <button type="button" class="icon-btn" id="logClose" aria-label="Закрыть" data-i18n-aria="modal_close">×</button>
    </div>
    <div class="muted small" data-i18n="log_desc">Последние записи панели и Xray</div>
    <pre id="logBox">—</pre>
    <div class="row" style="margin-top:12px">
      <button type="button" class="btn btn-ghost btn-sm" id="btnLog" data-i18n="log_refresh">Обновить журнал</button>
    </div>
  </div>
</div>

<script>
(function () {
  'use strict';
  var LANGS = ['ru', 'es', 'en'];
  var LOCALES = { ru: 'ru-RU', es: 'es-ES', en: 'en-US' };
  var I18N = {
    ru: {
      title_page: 'SamXrayTV — VLESS клиент',
      nav_sections: 'Разделы',
      tab_home: 'Главная',
      tab_servers: 'Серверы',
      tab_settings: 'Настройки',
      btn_log: 'Журнал',
      btn_add: '+ Добавить',
      status_connected: 'Подключено',
      status_connecting: 'Подключение…',
      status_disconnected: 'Отключено',
      status_offline: 'Нет связи',
      status_offline_pill: 'Офлайн',
      hint_connected: 'VPN активен · {srv}',
      hint_connecting: 'Подключение к серверу…',
      hint_click: 'Нажмите для подключения',
      hint_no_sub: 'Сначала добавьте подписку',
      power_off_title: 'Включить VPN',
      power_on_title: 'Выключить VPN',
      power_aria: 'Включить или выключить VPN',
      btn_refresh: '↻ Обновить',
      btn_check_ip: 'Проверить IP',
      pick_head: 'Выберите сервер',
      pick_auto_badge: 'Авто',
      pick_auto_chip: 'АВТО',
      chip_best_ping: 'BEST PING',
      pick_no_sub: 'Подписка не загружена',
      pick_auto_addr: 'лучший сервер по задержке',
      pick_add_link: 'Добавьте ссылку на подписку',
      stat_up: 'Отправлено',
      stat_time: 'В сети',
      stat_down: 'Получено',
      traffic_limit_title: 'Лимит трафика: {v}',
      strip_servers: 'серверов: {n}',
      strip_until: 'до {d}',
      strip_updated: 'обновлено {d}',
      strip_traffic: 'трафик {used} / {total}',
      strip_no_sub: 'Подписка не загружена',
      ip_external: 'Внешний IP: {ip}',
      banner_no_sub: 'Подписка не загружена. Нажмите «+ Добавить» и вставьте ссылку на подписку VLESS.',
      banner_error: 'Ошибка: {err}',
      iptables_on: 'включён',
      iptables_off: 'выключен',
      settings_subtitle: 'Подписки, диагностика и журнал панели',
      settings_saved_subs: 'Сохранённые подписки',
      settings_add_hint: 'Новую подписку добавьте кнопкой «+ Добавить» в шапке.',
      settings_connection: 'Соединение',
      kv_server: 'Сервер',
      kv_iptables: 'Перехват iptables',
      kv_external_ip: 'Внешний IP',
      settings_session: 'Сессия',
      settings_session_desc: 'Веб-панель SamXrayTV на порту 18080. Выход завершает только браузерную сессию — VPN продолжает работать.',
      settings_logout: 'Выйти из панели',
      settings_ping_title: 'Пинг',
      settings_ping_desc: 'Через прокси (GET) — GET https://www.gstatic.com/generate_204 через каждый сервер, keep-alive выключен, повтор только при быстрой ошибке; режим по умолчанию, как в Happ. TCP — прямое TCP-подключение к серверу.',
      settings_split_title: 'Split tunnel',
      settings_split_desc: 'Домены и IP-адреса, которые идут напрямую, минуя VPN. Домены резолвятся в IP и обновляются каждые 5 минут; применяется при включённом VPN.',
      settings_split_enable: 'Включить',
      settings_split_domains: 'Домены (по одному на строку)',
      settings_split_ips: 'IP-адреса и подсети (CIDR)',
      settings_split_domains_ph: 'youtube.com\nnetflix.com',
      settings_split_ips_ph: '203.0.113.7\n198.51.100.0/24',
      btn_save: 'Сохранить',
      split_saved: 'Сохранено',
      btn_qr: 'QR',
      qr_title: 'QR-код подписки',
      qr_desc: 'Отсканируйте камерой телефона или в приложении-клиенте.',
      qr_need_url: 'Сначала введите ссылку подписки.',
      ping_mode_tcp: 'TCP',
      ping_mode_proxy: 'Через прокси (GET)',
      settings_lang_title: 'Язык интерфейса',
      settings_lang_desc: 'Выберите язык веб-панели. По умолчанию — русский.',
      settings_no_subs: 'Сохранённых подписок пока нет — добавьте первую выше.',
      badge_active: 'активна',
      group_toggle: 'Свернуть или развернуть подписку',
      btn_update: 'Обновить',
      btn_connect: 'Подключить',
      btn_delete: 'Удалить',
      sub_servers: 'серверов: {n}',
      sub_updated: 'обновлено {d}',
      meta_servers: '{n} серверов',
      active_sub: 'Активная подписка',
      auto_server_name: 'Авто — лучший пинг',
      auto_server_desc: 'Выбирает лучший сервер подписки',
      inactive_sub_many: 'Подключите подписку, чтобы увидеть {n} серверов.',
      inactive_sub_one: 'Подключите подписку, чтобы увидеть её серверы.',
      empty_search: 'Ничего не найдено по запросу «{q}»',
      empty_no_subs: 'Подписок пока нет — нажмите «+ Добавить».',
      servers_summary: 'Серверов: {n} · подписок: {m}',
      servers_found: ' · найдено: {k}',
      search_placeholder: 'Поиск по серверам и подпискам',
      title_refresh: 'Обновить',
      title_ping: 'Пинг',
      title_delete: 'Удалить',
      title_none: 'Нет ответа',
      ping_aria: 'Пинг…',
      ping_timeout: 'таймаут',
      modal_new_sub: 'Новая подписка',
      modal_close: 'Закрыть',
      modal_sub_desc: 'Вставьте ссылку на подписку — панель скачает список VLESS-серверов.',
      modal_loading: 'Загрузка…',
      modal_load: 'Загрузить',
      modal_cancel: 'Отмена',
      modal_tab_sub: 'Подписка',
      modal_tab_manual: 'Вручную',
      modal_manual_desc: 'Вставьте прокси или конфиги по одной ссылке на строку: vless://, vmess://, trojan://, ss://, socks5://, http:// (порт обязателен).',
      modal_add_manual: 'Добавить',
      manual_empty: 'Вставьте хотя бы одну ссылку',
      log_title: 'Журнал',
      log_desc: 'Последние записи панели и Xray',
      log_refresh: 'Обновить журнал',
      log_loading: 'загрузка…',
      confirm_delete: 'Удалить подписку?\n{url}',
      err_request: 'Ошибка запроса: {e}',
      err_prefix: 'Ошибка: {e}',
      ip_checking: 'проверка…',
      ip_error: 'Ошибка: {e}',
      ip_unknown: 'неизвестно',
      ip_check_error: 'Ошибка проверки IP',
      ip_error_short: 'ошибка',
      offline_hint: 'панель не отвечает'
    },
    es: {
      title_page: 'SamXrayTV — cliente VLESS',
      nav_sections: 'Secciones',
      tab_home: 'Inicio',
      tab_servers: 'Servidores',
      tab_settings: 'Ajustes',
      btn_log: 'Registro',
      btn_add: '+ Añadir',
      status_connected: 'Conectado',
      status_connecting: 'Conectando…',
      status_disconnected: 'Desconectado',
      status_offline: 'Sin conexión',
      status_offline_pill: 'Sin conexión',
      hint_connected: 'VPN activa · {srv}',
      hint_connecting: 'Conectando al servidor…',
      hint_click: 'Pulsa para conectar',
      hint_no_sub: 'Primero añade una suscripción',
      power_off_title: 'Activar VPN',
      power_on_title: 'Desactivar VPN',
      power_aria: 'Activar o desactivar VPN',
      btn_refresh: '↻ Actualizar',
      btn_check_ip: 'Comprobar IP',
      pick_head: 'Elige un servidor',
      pick_auto_badge: 'Auto',
      pick_auto_chip: 'AUTO',
      chip_best_ping: 'BEST PING',
      pick_no_sub: 'Suscripción no cargada',
      pick_auto_addr: 'mejor servidor por latencia',
      pick_add_link: 'Añade un enlace de suscripción',
      stat_up: 'Subida',
      stat_time: 'En línea',
      stat_down: 'Descarga',
      traffic_limit_title: 'Límite de tráfico: {v}',
      strip_servers: 'servidores: {n}',
      strip_until: 'hasta {d}',
      strip_updated: 'actualizado {d}',
      strip_traffic: 'tráfico {used} / {total}',
      strip_no_sub: 'Suscripción no cargada',
      ip_external: 'IP externa: {ip}',
      banner_no_sub: 'Suscripción no cargada. Pulsa «+ Añadir» e inserta el enlace de suscripción VLESS.',
      banner_error: 'Error: {err}',
      iptables_on: 'activado',
      iptables_off: 'desactivado',
      settings_subtitle: 'Suscripciones, diagnóstico y registro del panel',
      settings_saved_subs: 'Suscripciones guardadas',
      settings_add_hint: 'Añade una nueva suscripción con el botón «+ Añadir» de la cabecera.',
      settings_connection: 'Conexión',
      kv_server: 'Servidor',
      kv_iptables: 'Interceptación iptables',
      kv_external_ip: 'IP externa',
      settings_session: 'Sesión',
      settings_session_desc: 'Panel web SamXrayTV en el puerto 18080. Cerrar sesión solo finaliza la sesión del navegador — la VPN sigue activa.',
      settings_logout: 'Cerrar sesión',
      settings_ping_title: 'Ping',
      settings_ping_desc: 'Vía proxy (GET) — GET a https://www.gstatic.com/generate_204 a través de cada servidor, keep-alive desactivado, reintento solo ante error rápido; modo por defecto, como en Happ. TCP — conexión TCP directa al servidor.',
      settings_split_title: 'Split tunnel',
      settings_split_desc: 'Dominios e IP que van directamente, sin pasar por la VPN. Los dominios se resuelven a IP y se actualizan cada 5 minutos; se aplica con la VPN activa.',
      settings_split_enable: 'Activar',
      settings_split_domains: 'Dominios (uno por línea)',
      settings_split_ips: 'IP y subredes (CIDR)',
      settings_split_domains_ph: 'youtube.com\nnetflix.com',
      settings_split_ips_ph: '203.0.113.7\n198.51.100.0/24',
      btn_save: 'Guardar',
      split_saved: 'Guardado',
      btn_qr: 'QR',
      qr_title: 'Código QR de la suscripción',
      qr_desc: 'Escanea con la cámara del teléfono o en la app cliente.',
      qr_need_url: 'Introduce primero el enlace de la suscripción.',
      ping_mode_tcp: 'TCP',
      ping_mode_proxy: 'Vía proxy (GET)',
      settings_lang_title: 'Idioma de la interfaz',
      settings_lang_desc: 'Elige el idioma del panel web. Por defecto: ruso.',
      settings_no_subs: 'Aún no hay suscripciones guardadas — añade la primera arriba.',
      badge_active: 'activa',
      group_toggle: 'Contraer o expandir suscripción',
      btn_update: 'Actualizar',
      btn_connect: 'Conectar',
      btn_delete: 'Eliminar',
      sub_servers: 'servidores: {n}',
      sub_updated: 'actualizado {d}',
      meta_servers: '{n} servidores',
      active_sub: 'Suscripción activa',
      auto_server_name: 'Auto — mejor ping',
      auto_server_desc: 'Elige el mejor servidor de la suscripción',
      inactive_sub_many: 'Conecta la suscripción para ver {n} servidores.',
      inactive_sub_one: 'Conecta la suscripción para ver sus servidores.',
      empty_search: 'Nada encontrado para «{q}»',
      empty_no_subs: 'Aún no hay suscripciones — pulsa «+ Añadir».',
      servers_summary: 'Servidores: {n} · suscripciones: {m}',
      servers_found: ' · encontrados: {k}',
      search_placeholder: 'Buscar servidores y suscripciones',
      title_refresh: 'Actualizar',
      title_ping: 'Ping',
      title_delete: 'Eliminar',
      title_none: 'Sin respuesta',
      ping_aria: 'Ping…',
      ping_timeout: 'timeout',
      modal_new_sub: 'Nueva suscripción',
      modal_close: 'Cerrar',
      modal_sub_desc: 'Pega el enlace de suscripción — el panel descargará la lista de servidores VLESS.',
      modal_loading: 'Cargando…',
      modal_load: 'Cargar',
      modal_cancel: 'Cancelar',
      modal_tab_sub: 'Suscripción',
      modal_tab_manual: 'Manual',
      modal_manual_desc: 'Pega proxies o configuraciones, un enlace por línea: vless://, vmess://, trojan://, ss://, socks5://, http:// (puerto obligatorio).',
      modal_add_manual: 'Añadir',
      manual_empty: 'Pega al menos un enlace',
      log_title: 'Registro',
      log_desc: 'Últimas entradas del panel y Xray',
      log_refresh: 'Actualizar registro',
      log_loading: 'cargando…',
      confirm_delete: '¿Eliminar la suscripción?\n{url}',
      err_request: 'Error de solicitud: {e}',
      err_prefix: 'Error: {e}',
      ip_checking: 'comprobando…',
      ip_error: 'Error: {e}',
      ip_unknown: 'desconocido',
      ip_check_error: 'Error al comprobar la IP',
      ip_error_short: 'error',
      offline_hint: 'el panel no responde'
    },
    en: {
      title_page: 'SamXrayTV — VLESS client',
      nav_sections: 'Sections',
      tab_home: 'Home',
      tab_servers: 'Servers',
      tab_settings: 'Settings',
      btn_log: 'Log',
      btn_add: '+ Add',
      status_connected: 'Connected',
      status_connecting: 'Connecting…',
      status_disconnected: 'Disconnected',
      status_offline: 'No connection',
      status_offline_pill: 'Offline',
      hint_connected: 'VPN active · {srv}',
      hint_connecting: 'Connecting to server…',
      hint_click: 'Tap to connect',
      hint_no_sub: 'Add a subscription first',
      power_off_title: 'Turn VPN on',
      power_on_title: 'Turn VPN off',
      power_aria: 'Turn VPN on or off',
      btn_refresh: '↻ Refresh',
      btn_check_ip: 'Check IP',
      pick_head: 'Choose a server',
      pick_auto_badge: 'Auto',
      pick_auto_chip: 'AUTO',
      chip_best_ping: 'BEST PING',
      pick_no_sub: 'No subscription loaded',
      pick_auto_addr: 'best server by latency',
      pick_add_link: 'Add a subscription link',
      stat_up: 'Upload',
      stat_time: 'Time online',
      stat_down: 'Download',
      traffic_limit_title: 'Traffic limit: {v}',
      strip_servers: 'servers: {n}',
      strip_until: 'until {d}',
      strip_updated: 'updated {d}',
      strip_traffic: 'traffic {used} / {total}',
      strip_no_sub: 'No subscription loaded',
      ip_external: 'External IP: {ip}',
      banner_no_sub: 'No subscription loaded. Press «+ Add» and paste a VLESS subscription link.',
      banner_error: 'Error: {err}',
      iptables_on: 'enabled',
      iptables_off: 'disabled',
      settings_subtitle: 'Subscriptions, diagnostics and panel log',
      settings_saved_subs: 'Saved subscriptions',
      settings_add_hint: 'Add a new subscription with the «+ Add» button in the header.',
      settings_connection: 'Connection',
      kv_server: 'Server',
      kv_iptables: 'iptables interception',
      kv_external_ip: 'External IP',
      settings_session: 'Session',
      settings_session_desc: 'SamXrayTV web panel on port 18080. Logging out ends only the browser session — the VPN keeps running.',
      settings_logout: 'Log out of panel',
      settings_ping_title: 'Ping',
      settings_ping_desc: 'Via proxy (GET) — GET https://www.gstatic.com/generate_204 through each server, keep-alive disabled, retry only on a fast failure; default mode, like Happ. TCP — direct TCP connection to the server.',
      settings_split_title: 'Split tunnel',
      settings_split_desc: 'Domains and IPs that go direct, bypassing the VPN. Domains are resolved to IPs and refreshed every 5 minutes; applied while the VPN is on.',
      settings_split_enable: 'Enable',
      settings_split_domains: 'Domains (one per line)',
      settings_split_ips: 'IPs and subnets (CIDR)',
      settings_split_domains_ph: 'youtube.com\nnetflix.com',
      settings_split_ips_ph: '203.0.113.7\n198.51.100.0/24',
      btn_save: 'Save',
      split_saved: 'Saved',
      btn_qr: 'QR',
      qr_title: 'Subscription QR code',
      qr_desc: 'Scan with your phone camera or a client app.',
      qr_need_url: 'Enter a subscription link first.',
      ping_mode_tcp: 'TCP',
      ping_mode_proxy: 'Via proxy (GET)',
      settings_lang_title: 'Interface language',
      settings_lang_desc: 'Choose the web panel language. Default is Russian.',
      settings_no_subs: 'No saved subscriptions yet — add the first one above.',
      badge_active: 'active',
      group_toggle: 'Collapse or expand subscription',
      btn_update: 'Update',
      btn_connect: 'Connect',
      btn_delete: 'Delete',
      sub_servers: 'servers: {n}',
      sub_updated: 'updated {d}',
      meta_servers: '{n} servers',
      active_sub: 'Active subscription',
      auto_server_name: 'Auto — best ping',
      auto_server_desc: 'Picks the best server in the subscription',
      inactive_sub_many: 'Connect the subscription to see {n} servers.',
      inactive_sub_one: 'Connect the subscription to see its servers.',
      empty_search: 'Nothing found for «{q}»',
      empty_no_subs: 'No subscriptions yet — press «+ Add».',
      servers_summary: 'Servers: {n} · subscriptions: {m}',
      servers_found: ' · found: {k}',
      search_placeholder: 'Search servers and subscriptions',
      title_refresh: 'Refresh',
      title_ping: 'Ping',
      title_delete: 'Delete',
      title_none: 'No response',
      ping_aria: 'Ping…',
      ping_timeout: 'timeout',
      modal_new_sub: 'New subscription',
      modal_close: 'Close',
      modal_sub_desc: 'Paste the subscription link — the panel will download the VLESS server list.',
      modal_loading: 'Loading…',
      modal_load: 'Load',
      modal_cancel: 'Cancel',
      modal_tab_sub: 'Subscription',
      modal_tab_manual: 'Manual',
      modal_manual_desc: 'Paste proxies or configs, one link per line: vless://, vmess://, trojan://, ss://, socks5://, http:// (port required).',
      modal_add_manual: 'Add',
      manual_empty: 'Paste at least one link',
      log_title: 'Log',
      log_desc: 'Latest panel and Xray entries',
      log_refresh: 'Refresh log',
      log_loading: 'loading…',
      confirm_delete: 'Delete subscription?\n{url}',
      err_request: 'Request error: {e}',
      err_prefix: 'Error: {e}',
      ip_checking: 'checking…',
      ip_error: 'Error: {e}',
      ip_unknown: 'unknown',
      ip_check_error: 'IP check failed',
      ip_error_short: 'error',
      offline_hint: 'panel is not responding'
    }
  };

  function readLang() {
    var saved = 'ru';
    try {
      var v = localStorage.getItem('samxray_lang');
      if (v && LANGS.indexOf(v) >= 0) saved = v;
    } catch (e) {}
    return saved;
  }
  var lang = readLang();

  function t(k, vars) {
    var d = I18N[lang] || I18N.ru;
    var s = d[k];
    if (s == null) s = I18N.ru[k];
    if (s == null) s = k;
    if (vars) {
      s = s.replace(/\{(\w+)\}/g, function (m, name) {
        return vars[name] != null ? String(vars[name]) : m;
      });
    }
    return s;
  }
  function loc() { return LOCALES[lang] || 'ru-RU'; }

  var S = null;
  var currentTab = 'home';
  var lastIp = '';
  var busy = false;
  var pings = {};
  var speed = { running: false, up: 0, down: 0, upTotal: 0, downTotal: 0 };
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
  function fmtSpeed(bps) {
    bps = Number(bps) || 0;
    if (bps < 1) return '0 B/s';
    return fmtBytes(Math.round(bps)) + '/s';
  }
  function renderSpeed() {
    $('statUp').textContent = speed.running ? fmtSpeed(speed.up) : '—';
    $('statDown').textContent = speed.running ? fmtSpeed(speed.down) : '—';
    $('statUp').title = speed.running ? fmtBytes(speed.upTotal || 0) : '';
  }
  function pollSpeed() {
    return api('/api/speed').then(function (sp) {
      if (!sp) return;
      speed = sp;
      renderSpeed();
    }).catch(function () {});
  }
  function fmtDur(sec) {
    sec = Math.max(0, Math.floor(Number(sec) || 0));
    var h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
    function p(v) { return v < 10 ? '0' + v : '' + v; }
    return p(h) + ':' + p(m) + ':' + p(s);
  }
  function fmtDate(ts) {
    if (!ts) return '';
    try { return new Date(ts * 1000).toLocaleDateString(loc()); } catch (e) { return ''; }
  }
  function fmtDateTime(ts) {
    if (!ts) return '';
    try { return new Date(ts * 1000).toLocaleString(loc()); } catch (e) { return ''; }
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
  function protoLabel(p) {
    p = String(p || 'vless').toLowerCase();
    if (p === 'shadowsocks') return 'SS';
    if (p === 'socks') return 'SOCKS5';
    return p.toUpperCase();
  }
  function protoChips(s) {
    if (!s) return '';
    var p = String(s.protocol || 'vless').toLowerCase();
    var parts = ['<span class="chip">' + esc(protoLabel(p)) + '</span>'];
    if (p === 'vless' || p === 'vmess' || p === 'trojan' || p === 'shadowsocks') {
      if (s.type) parts.push('<span class="chip type">' + esc(String(s.type).toUpperCase()) + '</span>');
      if (s.security && s.security !== 'none') parts.push('<span class="chip sec">' + esc(String(s.security).toUpperCase()) + '</span>');
    }
    return parts.join('');
  }
  function selectedServer() {
    if (!S || S.selected < 0 || !S.servers) return null;
    for (var i = 0; i < S.servers.length; i++) if (S.servers[i].index === S.selected) return S.servers[i];
    return null;
  }
  function serverLabel() {
    var s = selectedServer();
    return s ? cleanName(s.name) : t('auto_server_name');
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

  function applyLang(next) {
    if (LANGS.indexOf(next) < 0) next = 'ru';
    lang = next;
    try { localStorage.setItem('samxray_lang', lang); } catch (e) {}
    document.documentElement.lang = lang;
    document.title = t('title_page');
    var nodes = document.querySelectorAll('[data-i18n]');
    for (var i = 0; i < nodes.length; i++) nodes[i].textContent = t(nodes[i].getAttribute('data-i18n'));
    var ph = document.querySelectorAll('[data-i18n-placeholder]');
    for (var j = 0; j < ph.length; j++) ph[j].setAttribute('placeholder', t(ph[j].getAttribute('data-i18n-placeholder')));
    var tt = document.querySelectorAll('[data-i18n-title]');
    for (var k = 0; k < tt.length; k++) tt[k].setAttribute('title', t(tt[k].getAttribute('data-i18n-title')));
    var ar = document.querySelectorAll('[data-i18n-aria]');
    for (var a = 0; a < ar.length; a++) ar[a].setAttribute('aria-label', t(ar[a].getAttribute('data-i18n-aria')));
    var sel = $('langSel');
    if (sel) sel.value = lang;
    if (S) render(S);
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
    var statusText = running ? t('status_connected') : (waiting ? t('status_connecting') : t('status_disconnected'));
    $('pillText').textContent = statusText;
    $('stateBig').textContent = statusText;
    $('stateHint').textContent = running ? t('hint_connected', { srv: serverLabel() })
      : (waiting ? t('hint_connecting')
      : ((st.servers && st.servers.length) ? t('hint_click') : t('hint_no_sub')));

    var power = $('powerBtn');
    power.disabled = busy || waiting || !(st.servers && st.servers.length) && !running && !st.enabled;
    power.title = running ? t('power_on_title') : t('power_off_title');

    var sel = selectedServer();
    $('pickFlag').textContent = sel ? flagOf(sel.name) : (st.servers && st.servers.length ? '🚀' : '🌐');
    $('pickName').textContent = st.servers && st.servers.length ? serverLabel() : t('pick_no_sub');
    $('pickProto').innerHTML = sel ? protoChips(sel) : (st.servers && st.servers.length ? '<span class="chip">' + esc(t('pick_auto_chip')) + '</span><span class="chip type">' + esc(t('chip_best_ping')) + '</span>' : '');
    $('pickAddr').textContent = sel ? (sel.address + ':' + sel.port) : (st.servers && st.servers.length ? t('pick_auto_addr') : t('pick_add_link'));
    $('pickAuto').hidden = !!sel || !(st.servers && st.servers.length);

    renderSpeed();
    var down = $('statDown');
    down.title = st.total ? t('traffic_limit_title', { v: fmtBytes(st.total) }) : '';
    $('statTime').textContent = running ? fmtDur(st.uptime) : '—';

    var strip = [];
    if (st.title) strip.push('<strong>' + esc(st.title) + '</strong>');
    strip.push('<span>' + esc(t('strip_servers', { n: (st.servers || []).length })) + '</span>');
    if (st.expire) strip.push('<span>' + esc(t('strip_until', { d: fmtDate(st.expire) })) + '</span>');
    if (st.updatedAt) strip.push('<span>' + esc(t('strip_updated', { d: fmtDateTime(st.updatedAt) })) + '</span>');
    if (st.total) strip.push('<span>' + esc(t('strip_traffic', { used: fmtBytes((st.upload || 0) + (st.download || 0)), total: fmtBytes(st.total) })) + '</span>');
    if (st.announce) strip.push('<div class="announce">' + esc(st.announce) + '</div>');
    $('subStrip').innerHTML = strip.length ? strip.join('') : '<span class="muted">' + esc(t('strip_no_sub')) + '</span>';

    var err = $('errBox');
    if (st.lastError) { err.hidden = false; err.textContent = st.lastError; } else { err.hidden = true; }

    var banner = $('banner');
    if (!(st.servers && st.servers.length)) {
      banner.hidden = false;
      banner.textContent = t('banner_no_sub');
    } else if (st.lastError) {
      banner.hidden = false;
      banner.textContent = t('banner_error', { err: st.lastError });
    } else {
      banner.hidden = true;
    }

    $('srvCount').textContent = String((st.servers || []).length);
    if (lastIp) { $('ipLine').textContent = t('ip_external', { ip: lastIp }); $('setIp').textContent = lastIp; }

    if (currentTab === 'servers' && !groupAnimating) renderServers();
    if (currentTab === 'settings') renderSettings();
    renderHomeExtras(st);
  }

  function renderHomeExtras(st) {
    $('setVpn').textContent = st.running ? t('status_connected') : (st.enabled ? t('status_connecting') : t('status_disconnected'));
    $('setSrv').textContent = serverLabel();
    $('setIpt').textContent = st.iptables ? t('iptables_on') : t('iptables_off');
  }

  function subLabel(s) {
    return s.title || s.url;
  }

  function renderSettings() {
    if (!S) return;
    var subs = S.subs || [];
    var list = $('subList');
    if (!subs.length) {
      list.innerHTML = '<div class="empty">' + esc(t('settings_no_subs')) + '</div>';
    } else {
      list.innerHTML = subs.map(function (s, i) {
        var active = s.url === S.subURL;
        var parts = [];
        if (s.servers) parts.push(t('sub_servers', { n: s.servers }));
        if (s.updatedAt) parts.push(t('sub_updated', { d: fmtDateTime(s.updatedAt) }));
        return '<div class="subrow">' +
          '<div class="subinfo">' +
            '<div class="subtitle">' + esc(subLabel(s)) + (active ? ' <span class="badge">' + esc(t('badge_active')) + '</span>' : '') + '</div>' +
            '<div class="suburl">' + esc(s.url) + '</div>' +
            (parts.length ? '<div class="submeta">' + esc(parts.join(' · ')) + '</div>' : '') +
          '</div>' +
          '<div class="subactions">' +
            '<button type="button" class="btn btn-mini ' + (active ? 'btn-ghost' : 'btn-primary') + '" data-act="use" data-idx="' + i + '">' + esc(active ? t('btn_update') : t('btn_connect')) + '</button>' +
            '<button type="button" class="btn btn-mini btn-ghost" data-act="qr" data-idx="' + i + '">' + esc(t('btn_qr')) + '</button>' +
            '<button type="button" class="btn btn-mini btn-danger" data-act="delete" data-idx="' + i + '">' + esc(t('btn_delete')) + '</button>' +
          '</div>' +
        '</div>';
      }).join('');
    }
    var pm = $('pingModeSel');
    if (pm && document.activeElement !== pm) pm.value = S.pingMode || 'proxy';
    var se = $('splitEnabled');
    if (se) se.checked = !!S.splitEnabled;
    var sd = $('splitDomains');
    if (sd && document.activeElement !== sd) sd.value = (S.splitDomains || []).join('\n');
    var si = $('splitIPs');
    if (si && document.activeElement !== si) si.value = (S.splitIPs || []).join('\n');
    renderHomeExtras(S);
  }

  var ICON_CHEVRON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="m6 9 6 6 6-6"/></svg>';
  var ICON_REFRESH = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>';
  var ICON_PING = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4.9 18.5a9 9 0 1 1 14.2 0"/><path d="m12 14 4.2-5.2"/><circle cx="12" cy="14" r="1.6" fill="currentColor" stroke="none"/><path d="M5.2 13.8h1.2M18.8 13.8h-1.2M8 9.3l.9.9M16 9.3l-.9.9M12 7.2v1.3"/></svg>';
  var ICON_TRASH = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7h16"/><path d="M9.5 7V4.5h5V7"/><path d="M6.5 7l1 12.5h9l1-12.5"/><path d="M10.2 10.8v5.4M13.8 10.8v5.4"/></svg>';

  function latBadge(idx, order) {
    var v = pings[idx];
    if (v === undefined) {
      if (!pingBusy) return '';
      var d = Math.round((order || 0) * 22);
      return '<span class="lat-dots" data-ping-idx="' + idx + '" style="--d:' + d + 'ms" aria-label="' + esc(t('ping_aria')) + '"><i></i><i></i><i></i></span>';
    }
    if (v < 0) return '<span class="lat bad" data-ping-idx="' + idx + '" title="' + esc(t('title_none')) + '">' + esc(t('ping_timeout')) + '</span>';
    var cls = v < 120 ? 'ok' : (v < 350 ? 'mid' : 'bad');
    return '<span class="lat ' + cls + '" data-ping-idx="' + idx + '">' + v + ' ms</span>';
  }

  function updatePing(idx) {
    var el = document.querySelector('[data-ping-idx="' + idx + '"]');
    if (!el) return;
    var tmp = document.createElement('span');
    tmp.innerHTML = latBadge(idx);
    if (tmp.firstChild) el.parentNode.replaceChild(tmp.firstChild, el);
  }

  function consumePingLine(line) {
    var obj;
    try { obj = JSON.parse(line); } catch (e) { return; }
    if (obj && obj.i !== undefined) {
      pings[obj.i] = obj.ms;
      updatePing(obj.i);
    }
  }

  function pingAll() {
    if (pingBusy) return;
    if (!S || !(S.servers && S.servers.length)) return;
    pingBusy = true;
    pings = {};
    if (currentTab === 'servers') renderServers();
    var finish = function () {
      pingBusy = false;
      if (currentTab === 'servers') renderServers();
    };
    fetch('/api/ping', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ index: -1, stream: true })
    }).then(function (resp) {
      if (!resp.ok) throw new Error('ping ' + resp.status);
      if (!resp.body || !resp.body.getReader || !window.TextDecoder) {
        return resp.text().then(function (txt) {
          var lines = txt.split('\n');
          for (var i = 0; i < lines.length; i++) {
            if (lines[i].trim()) consumePingLine(lines[i]);
          }
        });
      }
      var reader = resp.body.getReader();
      var dec = new TextDecoder();
      var buf = '';
      var pump = function () {
        return reader.read().then(function (chunk) {
          if (chunk.done) {
            if (buf.trim()) consumePingLine(buf);
            return;
          }
          buf += dec.decode(chunk.value, { stream: true });
          var nl;
          while ((nl = buf.indexOf('\n')) >= 0) {
            var line = buf.slice(0, nl).trim();
            buf = buf.slice(nl + 1);
            if (line) consumePingLine(line);
          }
          return pump();
        });
      };
      return pump();
    }).catch(function () {
      pings = {};
    }).then(finish);
  }

  var collapsedGroups = {};
  try { collapsedGroups = JSON.parse(localStorage.getItem('samxray_collapsed') || '{}') || {}; } catch (e) { collapsedGroups = {}; }
  function saveCollapsed() {
    try { localStorage.setItem('samxray_collapsed', JSON.stringify(collapsedGroups)); } catch (e) {}
  }
  var groupAnimating = false;
  function toggleGroup(key, groupEl) {
    if (!key || !groupEl || groupEl._anim) return;
    var list = groupEl.querySelector('.srv-list');
    if (!list) return;
    var btn = groupEl.querySelector('.group-toggle');
    var collapsing = !collapsedGroups[key];
    if (collapsing) collapsedGroups[key] = 1;
    else delete collapsedGroups[key];
    saveCollapsed();
    var dur = 280;
    groupAnimating = true;
    groupEl._anim = true;
    if (btn) btn.setAttribute('aria-expanded', collapsing ? 'false' : 'true');
    var finish = function (collapse) {
      list.style.transition = '';
      list.style.height = '';
      list.style.opacity = '';
      list.style.display = collapse ? 'none' : '';
      groupEl._anim = false;
      groupAnimating = false;
    };
    if (collapsing) {
      groupEl.classList.add('collapsed');
      var start = list.offsetHeight;
      list.style.overflow = 'hidden';
      list.style.height = start + 'px';
      list.style.opacity = '1';
      void list.offsetHeight;
      list.style.transition = 'height ' + dur + 'ms ease, opacity ' + (dur - 60) + 'ms ease';
      list.style.height = '0px';
      list.style.opacity = '0';
      var done = false;
      var end = function () {
        if (done) return;
        done = true;
        list.removeEventListener('transitionend', onEnd);
        clearTimeout(tm);
        finish(true);
      };
      var onEnd = function (ev) { if (ev && ev.target !== list) return; end(); };
      list.addEventListener('transitionend', onEnd);
      var tm = setTimeout(end, dur + 100);
    } else {
      groupEl.classList.remove('collapsed');
      list.style.display = '';
      list.style.overflow = 'hidden';
      list.style.height = '0px';
      list.style.opacity = '0';
      void list.offsetHeight;
      var target = list.scrollHeight;
      list.style.transition = 'height ' + dur + 'ms ease, opacity ' + dur + 'ms ease';
      list.style.height = target + 'px';
      list.style.opacity = '1';
      var done2 = false;
      var end2 = function () {
        if (done2) return;
        done2 = true;
        list.removeEventListener('transitionend', onEnd2);
        clearTimeout(tm2);
        finish(false);
      };
      var onEnd2 = function (ev) { if (ev && ev.target !== list) return; end2(); };
      list.addEventListener('transitionend', onEnd2);
      var tm2 = setTimeout(end2, dur + 100);
    }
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
      groups.push({ url: activeURL, title: activeTitle || t('active_sub'), servers: servers, active: true, updatedAt: S.updatedAt });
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
        var autoName = t('auto_server_name');
        if (!q || autoName.toLowerCase().indexOf(q) >= 0 || 'авто'.indexOf(q) >= 0 || 'auto'.indexOf(q) >= 0 || titleMatch) {
          var autoSel = S.selected < 0;
          rows.push(
            '<button type="button" class="srv-row' + (autoSel ? ' sel' : '') + '" data-srv="-1">' +
              '<span class="flag sm">🚀</span>' +
              '<span class="srv-main"><span class="srv-name">' + esc(autoName) + '</span>' +
              '<span class="srv-meta"><span>' + esc(t('auto_server_desc')) + '</span></span></span>' +
              (autoSel ? '<span class="srv-check">✓</span>' : '<span class="srv-arrow">›</span>') +
            '</button>'
          );
        }
        for (var s = 0; s < grp.servers.length; s++) {
          var srv = grp.servers[s];
          var hay = (srv.name + ' ' + srv.address + ' ' + (srv.protocol || '') + ' ' + (srv.type || '') + ' ' + (srv.security || '')).toLowerCase();
          if (q && hay.indexOf(q) < 0 && !titleMatch) continue;
          var isSel = S.selected === srv.index;
          rows.push(
            '<button type="button" class="srv-row' + (isSel ? ' sel' : '') + '" data-srv="' + srv.index + '">' +
              '<span class="flag sm">' + esc(flagOf(srv.name)) + '</span>' +
              '<span class="srv-main">' +
                '<span class="srv-name">' + esc(cleanName(srv.name)) + '</span>' +
                '<span class="srv-meta">' + protoChips(srv) +
                '<span class="mono">' + esc(srv.address) + ':' + srv.port + '</span></span>' +
              '</span>' +
              latBadge(srv.index, rowOrder++) +
              (isSel ? '<span class="srv-check">✓</span>' : '<span class="srv-arrow">›</span>') +
            '</button>'
          );
        }
      } else {
        if (q && !titleMatch) continue;
        rows.push('<div class="srv-row inactive">' + esc(grp.count ? t('inactive_sub_many', { n: grp.count }) : t('inactive_sub_one')) + '</div>');
      }
      if (grp.active && rows.length === 0) continue;
      if (!grp.active && q && !titleMatch) continue;
      totalShown += grp.active ? rows.filter(function (r) { return r.indexOf('data-srv=') >= 0; }).length : (grp.count || 0);
      var meta = [];
      meta.push(grp.url);
      if (grp.active) meta.push(t('meta_servers', { n: (grp.servers || []).length }));
      else if (grp.count) meta.push(t('meta_servers', { n: grp.count }));
      if (grp.updatedAt) meta.push(t('sub_updated', { d: fmtDateTime(grp.updatedAt) }));
      var actions = '';
      if (grp.active) {
        actions = '<button type="button" class="btn btn-ghost btn-mini btn-icon' + (pingBusy ? ' spinning' : '') + '" data-gact="refresh" data-url="' + esc(grp.url) + '" title="' + esc(t('title_refresh')) + '" aria-label="' + esc(t('title_refresh')) + '">' + ICON_REFRESH + '</button>' +
                  '<button type="button" class="btn btn-violet btn-mini btn-icon" data-gact="ping" data-url="' + esc(grp.url) + '" title="' + esc(t('title_ping')) + '" aria-label="' + esc(t('title_ping')) + '" ' + (pingBusy ? 'disabled' : '') + '>' + ICON_PING + '</button>' +
                  '<button type="button" class="btn btn-danger btn-mini btn-icon" data-gact="delete" data-url="' + esc(grp.url) + '" title="' + esc(t('title_delete')) + '" aria-label="' + esc(t('title_delete')) + '">' + ICON_TRASH + '</button>';
      } else {
        actions = '<button type="button" class="btn btn-primary btn-mini" data-gact="use" data-url="' + esc(grp.url) + '">' + esc(t('btn_connect')) + '</button>' +
                  '<button type="button" class="btn btn-danger btn-mini btn-icon" data-gact="delete" data-url="' + esc(grp.url) + '" title="' + esc(t('title_delete')) + '" aria-label="' + esc(t('title_delete')) + '">' + ICON_TRASH + '</button>';
      }
      var colKey = grp.url || '__active__';
      var collapsed = !!collapsedGroups[colKey] && !q;
      html.push(
        '<div class="group' + (grp.active ? ' active' : '') + (collapsed ? ' collapsed' : '') + '">' +
          '<div class="group-head">' +
            '<div class="group-title-wrap" data-gtoggle="' + esc(colKey) + '">' +
              '<button type="button" class="group-toggle" data-gtoggle="' + esc(colKey) + '" aria-expanded="' + (collapsed ? 'false' : 'true') + '" title="' + esc(t('group_toggle')) + '" aria-label="' + esc(t('group_toggle')) + '">' + ICON_CHEVRON + '</button>' +
              '<div>' +
              '<div class="group-title">' + esc(grp.title) + (grp.active ? ' <span class="badge">' + esc(t('badge_active')) + '</span>' : '') + '</div>' +
              '<div class="group-sub">' + esc(meta.filter(Boolean).join(' · ')) + '</div>' +
            '</div></div>' +
            '<div class="group-actions">' + actions + '</div>' +
          '</div>' +
          '<div class="srv-list"' + (collapsed ? ' style="display:none"' : '') + '>' + rows.join('') + '</div>' +
        '</div>'
      );
    }
    if (!html.length) html.push('<div class="card empty">' + esc(q ? t('empty_search', { q: q }) : t('empty_no_subs')) + '</div>');
    $('serverGroups').innerHTML = html.join('');
    $('serversSummary').textContent = t('servers_summary', { n: servers.length, m: Math.max(1, groups.length) }) + (q ? t('servers_found', { k: totalShown }) : '');
  }

  var modalMode = 'sub';
  function syncModalBtn() {
    var b = $('modalAdd');
    var key = modalMode === 'sub' ? 'modal_load' : 'modal_add_manual';
    b.setAttribute('data-i18n', key);
    b.textContent = t(key);
  }
  function showModalPane(mode) {
    modalMode = mode === 'manual' ? 'manual' : 'sub';
    $('mTabSub').classList.toggle('on', modalMode === 'sub');
    $('mTabManual').classList.toggle('on', modalMode === 'manual');
    $('mPaneSub').hidden = modalMode !== 'sub';
    $('mPaneManual').hidden = modalMode !== 'manual';
    $('modalErr').textContent = '';
    syncModalBtn();
  }

  function addManual() {
    var text = ($('modalLinks').value || '').trim();
    if (!text) { $('modalErr').textContent = t('manual_empty'); return; }
    var b = $('modalAdd');
    b.disabled = true;
    b.textContent = t('modal_loading');
    $('modalErr').textContent = '';
    api('/api/manual', { links: text }).then(function (r) {
      if (r && r.error) { $('modalErr').textContent = r.error; return; }
      render(r);
      loadLog();
      $('modal').hidden = true;
      $('modalLinks').value = '';
    }).catch(function (e) {
      $('modalErr').textContent = t('err_request', { e: e });
    }).then(function () {
      b.disabled = false;
      syncModalBtn();
    });
  }

  function loadSub(url, onDone) {
    var u = String(url || '').trim();
    if (!u) return;
    var modalAdd = $('modalAdd');
    modalAdd.disabled = true; modalAdd.textContent = t('modal_loading');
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
      $('modalErr').textContent = t('err_request', { e: e });
      if (onDone) onDone(false);
    }).then(function () {
      modalAdd.disabled = false;
      syncModalBtn();
    });
  }

  function deleteSub(url) {
    if (!confirm(t('confirm_delete', { url: url }))) return;
    api('/api/sub/delete', { url: url }).then(function (r) {
      if (r && r.error) { alert(t('err_prefix', { e: r.error })); return; }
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
    $('ipLine').textContent = t('ip_checking');
    $('setIp').textContent = t('ip_checking');
    $('btnPing').disabled = true;
    $('btnIp2').disabled = true;
    api('/api/ip').then(function (r) {
      if (r && r.ip) {
        lastIp = r.ip;
        $('ipLine').textContent = t('ip_external', { ip: r.ip });
        $('setIp').textContent = r.ip;
      } else {
        $('ipLine').textContent = t('ip_error', { e: (r && r.error) || t('ip_unknown') });
        $('setIp').textContent = t('ip_error_short');
      }
    }).catch(function () {
      $('ipLine').textContent = t('ip_check_error');
      $('setIp').textContent = t('ip_error_short');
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
      $('stateBig').textContent = t('status_offline');
      $('stateHint').textContent = t('offline_hint');
      document.body.setAttribute('data-state', 'off');
      $('pill').className = 'pill';
      $('pillText').textContent = t('status_offline_pill');
    });
  }

  /* wiring */
  var tabs = document.querySelectorAll('.tab');
  for (var tb = 0; tb < tabs.length; tb++) {
    tabs[tb].addEventListener('click', function () { showTab(this.getAttribute('data-tab')); });
  }
  $('btnAdd').addEventListener('click', function () {
    $('modal').hidden = false;
    showModalPane(modalMode);
    var inp = modalMode === 'sub' ? $('modalUrl') : $('modalLinks');
    setTimeout(function () { inp.focus(); }, 30);
  });
  $('mTabSub').addEventListener('click', function () { showModalPane('sub'); });
  $('mTabManual').addEventListener('click', function () { showModalPane('manual'); });
  $('modalClose').addEventListener('click', function () { $('modal').hidden = true; });
  $('modalCancel').addEventListener('click', function () { $('modal').hidden = true; });
  $('modal').addEventListener('click', function (ev) { if (ev.target === this) this.hidden = true; });
  $('modalAdd').addEventListener('click', function () {
    if (modalMode === 'manual') { addManual(); return; }
    loadSub($('modalUrl').value, function (ok) {
      if (ok) { $('modal').hidden = true; $('modalUrl').value = ''; }
    });
  });
  $('modalUrl').addEventListener('keydown', function (ev) { if (ev.key === 'Enter') $('modalAdd').click(); });
  $('btnLogOpen').addEventListener('click', function () {
    $('logModal').hidden = false;
    $('logBox').textContent = t('log_loading');
    loadLog();
  });
  $('logClose').addEventListener('click', function () { $('logModal').hidden = true; });
  $('logModal').addEventListener('click', function (ev) { if (ev.target === this) this.hidden = true; });
  document.addEventListener('keydown', function (ev) {
    if (ev.key === 'Escape') { $('modal').hidden = true; $('logModal').hidden = true; $('qrModal').hidden = true; }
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
  $('langSel').addEventListener('change', function () { applyLang(this.value); });

  $('pingModeSel').addEventListener('change', function () {
    var mode = this.value;
    var sel = this;
    sel.disabled = true;
    api('/api/pingmode', { mode: mode }).then(function (r) {
      if (r && r.error) {
        $('errBox').hidden = false;
        $('errBox').textContent = r.error;
        return;
      }
      if (r && S) S.pingMode = r.pingMode || mode;
      pings = {};
      if (S && S.servers && S.servers.length) pingAll();
    }).catch(function (e) {
      $('errBox').hidden = false;
      $('errBox').textContent = t('err_request', { e: e });
    }).then(function () {
      sel.disabled = false;
    });
  });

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
    var tg = ev.target.closest('[data-gtoggle]');
    if (tg) {
      toggleGroup(tg.getAttribute('data-gtoggle'), tg.closest('.group'));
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
    var act = b.getAttribute('data-act');
    if (act === 'use') loadSub(subs[idx].url);
    else if (act === 'qr') openQR(subs[idx].url);
    else deleteSub(subs[idx].url);
  });

  function openQR(text) {
    text = String(text || '').trim();
    if (!text) return false;
    $('qrImg').src = '/api/qr?text=' + encodeURIComponent(text);
    $('qrUrl').textContent = text;
    $('qrModal').hidden = false;
    return true;
  }

  $('modalQr').addEventListener('click', function () {
    var text = modalMode === 'manual' ? $('modalLinks').value : $('modalUrl').value;
    if (!openQR(text)) {
      $('modalErr').textContent = t('qr_need_url');
      return;
    }
    $('modalErr').textContent = '';
  });
  $('qrClose').addEventListener('click', function () { $('qrModal').hidden = true; });
  $('qrModal').addEventListener('click', function (ev) { if (ev.target === this) this.hidden = true; });

  $('splitSave').addEventListener('click', function () {
    var btn = this;
    var lines = function (id) {
      return ($(id).value || '').split(/\r?\n/).map(function (s) { return s.trim(); }).filter(function (s) { return !!s; });
    };
    var msg = $('splitMsg');
    btn.disabled = true;
    msg.textContent = '…';
    api('/api/split', {
      enabled: $('splitEnabled').checked,
      domains: lines('splitDomains'),
      ips: lines('splitIPs')
    }).then(function (r) {
      if (r && r.error) {
        msg.textContent = r.error;
        return;
      }
      msg.textContent = t('split_saved');
      if (S && r) {
        S.splitEnabled = r.enabled;
        S.splitDomains = r.domains || [];
        S.splitIPs = r.ips || [];
      }
      if (typeof r.bypass !== 'undefined') {
        msg.textContent = t('split_saved') + ' · ' + r.bypass.length;
      }
    }).catch(function (e) {
      msg.textContent = t('err_request', { e: e });
    }).then(function () {
      btn.disabled = false;
    });
  });

  applyLang(lang);
  refresh();
  pollSpeed();
  setInterval(function () { if (!document.hidden) pollSpeed(); }, 1000);
  setInterval(function () { if (!document.hidden) refresh(); }, 5000);
})();
</script>
</body>
</html>
`
