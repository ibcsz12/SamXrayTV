package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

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
		UpdatedAt: a.meta.UpdatedAt,
		Announce:  a.meta.Announce,
		WebPage:   a.meta.WebPage,
		LastError: a.lastErr,
		Iptables:  !a.noIptables,
		Subs:      append([]SavedSub{}, a.state.Subs...),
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
	mux.HandleFunc("/api/log", a.withAuth(a.handleLog))
	return mux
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
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>SamXrayTV — VLESS клиент</title>
<style>
:root { color-scheme: dark; }
* { box-sizing: border-box; }
body { margin: 0; font: 15px/1.45 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; background: #0d1117; color: #e6edf3; }
.wrap { max-width: 880px; margin: 0 auto; padding: 24px 16px 60px; }
h1 { font-size: 22px; margin: 0 0 4px; letter-spacing: .3px; }
.sub { color: #8b949e; margin-bottom: 22px; font-size: 13px; }
.card { background: #161b22; border: 1px solid #30363d; border-radius: 10px; padding: 16px; margin-bottom: 14px; }
label { display: block; font-size: 12px; color: #8b949e; margin-bottom: 6px; text-transform: uppercase; letter-spacing: .4px; }
input, select { width: 100%; background: #0d1117; color: #e6edf3; border: 1px solid #30363d; border-radius: 7px; padding: 10px 12px; font-size: 14px; outline: none; }
input:focus, select:focus { border-color: #388bfd; }
.row { display: flex; gap: 10px; flex-wrap: wrap; align-items: center; }
.row > * { flex: 1 1 240px; }
button { cursor: pointer; border: 1px solid #30363d; background: #21262d; color: #e6edf3; border-radius: 7px; padding: 10px 14px; font-size: 14px; font-weight: 500; }
button:hover { background: #30363d; }
button.primary { background: #238636; border-color: #2ea043; }
button.primary:hover { background: #2ea043; }
button.danger { background: #b62324; border-color: #da3633; }
button.danger:hover { background: #da3633; }
button:disabled { opacity: .5; cursor: default; }
.status { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
.dot { display: inline-block; width: 10px; height: 10px; border-radius: 50%; margin-right: 8px; background: #6e7681; }
.dot.on { background: #3fb950; box-shadow: 0 0 8px #3fb950; }
.dot.off { background: #f85149; }
.meta { color: #8b949e; font-size: 13px; margin-top: 8px; }
.err { color: #f85149; font-size: 13px; margin-top: 8px; white-space: pre-wrap; }
.ip { font-size: 15px; color: #58a6ff; font-weight: 600; margin-top: 8px; }
pre { background: #010409; border: 1px solid #21262d; border-radius: 7px; padding: 10px; font-size: 12px; line-height: 1.4; max-height: 340px; overflow: auto; white-space: pre-wrap; word-break: break-word; margin: 8px 0 0; }
.subrow { display: flex; gap: 10px; align-items: center; justify-content: space-between; padding: 12px 0; border-top: 1px solid #21262d; }
.subrow:first-child { border-top: none; padding-top: 0; }
.subrow:last-child { padding-bottom: 0; }
.subinfo { min-width: 0; flex: 1 1 auto; }
.subtitle { font-weight: 600; overflow-wrap: anywhere; }
.suburl { font-size: 12px; color: #8b949e; overflow-wrap: anywhere; margin-top: 2px; }
.submeta { font-size: 12px; color: #6e7681; margin-top: 2px; }
.subactions { display: flex; gap: 8px; flex: 0 0 auto; }
.subactions button { padding: 7px 10px; font-size: 13px; }
.badge { display: inline-block; font-size: 11px; font-weight: 600; color: #3fb950; border: 1px solid #238636; border-radius: 999px; padding: 1px 7px; vertical-align: middle; margin-left: 6px; }
.empty { color: #6e7681; font-size: 13px; }
@media (max-width: 520px) { .wrap { padding: 16px 10px 40px; } button { width: 100%; } .subrow { flex-direction: column; align-items: stretch; } .subactions button { flex: 1 1 auto; } }
</style>
</head>
<body>
<div class="wrap">
  <div style="display:flex;justify-content:space-between;align-items:flex-start;gap:12px">
    <div>
      <h1>SamXrayTV</h1>
      <div class="sub">VLESS-клиент для телевизора · Happ-совместимые подписки</div>
    </div>
    <form method="post" action="/auth/logout" style="margin:0">
      <button type="submit" style="padding:7px 11px;font-size:13px">Выйти</button>
    </form>
  </div>

  <div class="card">
    <label>Ссылка подписки</label>
    <div class="row">
      <input id="subUrl" type="url" placeholder="https://..." autocomplete="off">
      <button class="primary" id="btnSub" onclick="loadSub()">Загрузить подписку</button>
    </div>
  </div>

  <div class="card">
    <label>Сохранённые подписки</label>
    <div id="subList"><div class="empty">—</div></div>
  </div>

  <div class="card">
    <div class="status">
      <div><span id="dot" class="dot"></span><strong id="stateText">загрузка…</strong></div>
      <div class="row" style="flex:0 0 auto">
        <button class="primary" id="btnToggle" onclick="toggleVPN()">Включить VPN</button>
      </div>
    </div>
    <div class="meta" id="subInfo"></div>
    <div id="errBox" class="err" style="display:none"></div>
  </div>

  <div class="card">
    <label>Сервер</label>
    <select id="serverSel" onchange="selectServer()"></select>
    <div class="row" style="margin-top:12px">
      <button id="btnIp" onclick="checkIP()" style="flex:0 0 auto">Проверить внешний IP</button>
      <div id="ipText" class="ip" style="flex:1 1 auto; margin:0"></div>
    </div>
  </div>

  <div class="card">
    <div class="row" style="justify-content:space-between">
      <label style="margin:0">Журнал</label>
      <button onclick="loadLog()" style="flex:0 0 auto; padding:6px 10px; font-size:13px">Обновить</button>
    </div>
    <pre id="logBox">—</pre>
  </div>
</div>
<script>
let S = null;
function esc(s){ return String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c])); }
function fmtDate(ts){ if(!ts) return '—'; try { return new Date(ts*1000).toLocaleDateString('ru-RU'); } catch(e){ return '—'; } }
function render(st){
  S = st;
  const dot = document.getElementById('dot');
  dot.className = 'dot ' + (st.running ? 'on' : 'off');
  document.getElementById('stateText').textContent = st.running ? 'VPN включён' : (st.enabled ? 'включение…' : 'VPN выключен');
  const btn = document.getElementById('btnToggle');
  btn.textContent = (st.running || st.enabled) ? 'Выключить VPN' : 'Включить VPN';
  btn.className = (st.running || st.enabled) ? 'danger' : 'primary';
  const subInput = document.getElementById('subUrl');
  if (document.activeElement !== subInput) subInput.value = st.subURL || '';
  const subs = st.subs || [];
  const list = document.getElementById('subList');
  if (!subs.length) {
    list.innerHTML = '<div class="empty">сохранённых подписок пока нет</div>';
  } else {
    list.innerHTML = subs.map((s, i) => {
      const active = s.url === st.subURL;
      const title = s.title || s.url;
      const parts = [];
      if (s.servers) parts.push('серверов: ' + s.servers);
      if (s.updatedAt) parts.push('обновлено ' + new Date(s.updatedAt * 1000).toLocaleString('ru-RU'));
      return '<div class="subrow">' +
        '<div class="subinfo">' +
          '<div class="subtitle">' + esc(title) + (active ? ' <span class="badge">активна</span>' : '') + '</div>' +
          '<div class="suburl">' + esc(s.url) + '</div>' +
          (parts.length ? '<div class="submeta">' + esc(parts.join(' · ')) + '</div>' : '') +
        '</div>' +
        '<div class="subactions">' +
          '<button' + (active ? '' : ' class="primary"') + ' data-act="use" data-idx="' + i + '">' + (active ? 'Обновить' : 'Подключить') + '</button>' +
          '<button class="danger" data-act="delete" data-idx="' + i + '">Удалить</button>' +
        '</div>' +
      '</div>';
    }).join('');
  }
  let info = [];
  if (st.title) info.push(st.title);
  info.push('серверов: ' + (st.servers ? st.servers.length : 0));
  if (st.expire) info.push('подписка до ' + fmtDate(st.expire));
  if (st.updatedAt) info.push('обновлено ' + new Date(st.updatedAt*1000).toLocaleString('ru-RU'));
  document.getElementById('subInfo').textContent = info.join(' · ');
  const sel = document.getElementById('serverSel');
  sel.innerHTML = '<option value="-1">Авто — лучший пинг</option>' +
    (st.servers || []).map(s => '<option value="'+s.index+'">'+esc(s.name)+' — '+esc(s.address)+':'+s.port+'</option>').join('');
  sel.value = String(st.selected);
  const err = document.getElementById('errBox');
  if (st.lastError) { err.style.display = 'block'; err.textContent = st.lastError; } else { err.style.display = 'none'; }
}
async function api(path, body, method){
  const opt = { method: method || 'GET', headers: {} };
  if (body !== undefined) { opt.method = 'POST'; opt.headers['Content-Type'] = 'application/json'; opt.body = JSON.stringify(body); }
  const r = await fetch(path, opt);
  return await r.json();
}
async function refresh(){ try { render(await api('/api/status')); } catch(e){ document.getElementById('stateText').textContent = 'нет связи с панелью'; } }
async function loadSub(url){
  const input = document.getElementById('subUrl');
  if (typeof url === 'string') input.value = url;
  const u = (typeof url === 'string' ? url : input.value).trim();
  if (!u) return;
  const b = document.getElementById('btnSub'); b.disabled = true; b.textContent = 'Загрузка…';
  try { render(await api('/api/sub', {url: u})); await loadLog(); } finally { b.disabled = false; b.textContent = 'Загрузить подписку'; }
}
async function deleteSub(url){
  if (!confirm('Удалить подписку?\n' + url)) return;
  const r = await api('/api/sub/delete', {url});
  if (r.error) { alert('Ошибка: ' + r.error); return; }
  render(r); await loadLog();
}
document.getElementById('subList').addEventListener('click', function(ev){
  const b = ev.target.closest('button[data-act]');
  if (!b) return;
  const s = (S && S.subs) ? S.subs[parseInt(b.getAttribute('data-idx'), 10)] : null;
  if (!s) return;
  if (b.getAttribute('data-act') === 'use') loadSub(s.url);
  else deleteSub(s.url);
});
async function toggleVPN(){
  const on = !(S && (S.running || S.enabled));
  const b = document.getElementById('btnToggle'); b.disabled = true;
  try { render(await api('/api/toggle', {enabled: on})); await loadLog(); } finally { b.disabled = false; }
}
async function selectServer(){
  const v = parseInt(document.getElementById('serverSel').value, 10);
  document.getElementById('ipText').textContent = '';
  render(await api('/api/select', {selected: v}));
}
async function checkIP(){
  const t = document.getElementById('ipText'); t.textContent = 'проверка…';
  try {
    const r = await api('/api/ip');
    t.textContent = r.ip ? ('IP: ' + r.ip) : ('ошибка: ' + (r.error || 'неизвестно'));
  } catch(e){ t.textContent = 'ошибка проверки'; }
}
async function loadLog(){
  try {
    const r = await api('/api/log');
    const lines = (r.app || []).slice().reverse().slice(0, 60).reverse().concat([''], ['— Xray —'], r.xray || []);
    document.getElementById('logBox').textContent = lines.join('\n') || '—';
  } catch(e){}
}
refresh();
setInterval(refresh, 5000);
</script>
</body>
</html>
`
