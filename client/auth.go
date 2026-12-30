package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var unixEpoch = time.Unix(0, 0)

const (
	panelPasswordFile = "panel.pass"
	panelSessionFile  = "panel.session"
	panelCookieName   = "samxray_auth"
	panelCookieMaxAge = 365 * 24 * 60 * 60
	panelAuthContext  = "samxraytv-panel-v1"
	maxAuthBodyBytes  = 1 << 12
)

// panelPassword reads the panel password from disk on every check so that a
// password rotation pushed by the installer takes effect without a restart.
// A missing or empty file fails closed: the panel stays locked until the
// installer (or the owner) provisions a password.
func (a *App) panelPassword() (string, bool) {
	raw, err := os.ReadFile(filepath.Join(a.dir, panelPasswordFile))
	if err != nil {
		return "", false
	}
	pass := strings.TrimRight(string(raw), "\r\n")
	if pass == "" {
		return "", false
	}
	return pass, true
}

func (a *App) sessionSecret() []byte {
	a.authMu.Lock()
	defer a.authMu.Unlock()
	if len(a.authSecret) > 0 {
		return a.authSecret
	}
	path := filepath.Join(a.dir, panelSessionFile)
	if raw, err := os.ReadFile(path); err == nil {
		if b, err := hex.DecodeString(strings.TrimSpace(string(raw))); err == nil && len(b) == 32 {
			a.authSecret = b
			return b
		}
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		a.log.Logf("auth: генерация секрета не удалась: %v", err)
		a.authSecret = []byte(a.dir)
		return a.authSecret
	}
	_ = os.WriteFile(path, []byte(hex.EncodeToString(b)), 0o600)
	a.authSecret = b
	return b
}

// cookieToken binds the cookie to both the random session secret and the
// current password, so changing panel.pass invalidates every issued cookie.
func (a *App) cookieToken(pass string) string {
	mac := hmac.New(sha256.New, a.sessionSecret())
	mac.Write([]byte(panelAuthContext))
	mac.Write([]byte{0})
	mac.Write([]byte(pass))
	return hex.EncodeToString(mac.Sum(nil))
}

func equalSecret(got, want string) bool {
	if got == "" || want == "" {
		return false
	}
	gh := sha256.Sum256([]byte(got))
	wh := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(gh[:], wh[:]) == 1
}

func (a *App) setPanelCookie(w http.ResponseWriter, pass string) {
	http.SetCookie(w, &http.Cookie{
		Name:     panelCookieName,
		Value:    a.cookieToken(pass),
		Path:     "/",
		MaxAge:   panelCookieMaxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// authorized returns true when the request carries a valid session cookie or
// valid HTTP Basic credentials. On a successful Basic check it also sets the
// cookie so scripts and single visits through curl stay logged in.
func (a *App) authorized(w http.ResponseWriter, r *http.Request) bool {
	pass, ok := a.panelPassword()
	if !ok {
		return false
	}
	if c, err := r.Cookie(panelCookieName); err == nil && equalSecret(c.Value, a.cookieToken(pass)) {
		return true
	}
	if _, p, ok := r.BasicAuth(); ok && equalSecret(p, pass) {
		a.setPanelCookie(w, pass)
		return true
	}
	return false
}

func (a *App) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.authorized(w, r) {
			next(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "требуется пароль"})
			return
		}
		// Browser requests go to the styled login page instead of a Basic
		// popup; the challenge header is never sent, so no browser prompt.
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next := r.URL.RequestURI()
			if !safeNextPath(next) {
				next = "/"
			}
			http.Redirect(w, r, "/auth?next="+url.QueryEscape(next), http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "SamXrayTV: требуется пароль\n")
	}
}

// safeNextPath only allows same-origin absolute paths, so a crafted
// ?next=//evil.example cannot turn the login page into an open redirect.
func safeNextPath(p string) bool {
	if p == "" || p[0] != '/' || strings.HasPrefix(p, "//") {
		return false
	}
	if strings.ContainsAny(p, "\\\r\n") {
		return false
	}
	u, err := url.Parse(p)
	if err != nil || u.IsAbs() || u.Host != "" {
		return false
	}
	return true
}

var authPageTmpl = template.Must(template.New("auth").Parse(`<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="theme-color" content="#0d1117">
<title>SamXrayTV — Вход</title>
<style>
:root { color-scheme: dark; }
* { box-sizing: border-box; -webkit-tap-highlight-color: transparent; }
html, body { height: 100%; }
body { margin: 0; font: 15px/1.45 system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", sans-serif; background: #0d1117; color: #e6edf3; display: flex; align-items: center; justify-content: center; min-height: 100vh; min-height: 100dvh; padding: 20px 14px calc(20px + env(safe-area-inset-bottom)); background-image: radial-gradient(1200px 500px at 50% -10%, rgba(56,139,253,.10), transparent 60%); }
.card { width: 100%; max-width: 380px; background: #161b22; border: 1px solid #30363d; border-radius: 14px; padding: 28px 22px 22px; box-shadow: 0 18px 50px rgba(0,0,0,.45); }
.brand { display: flex; align-items: center; gap: 12px; margin-bottom: 18px; }
.logo { width: 42px; height: 42px; border-radius: 11px; background: #21262d; border: 1px solid #30363d; display: flex; align-items: center; justify-content: center; flex: 0 0 auto; }
.logo svg { width: 22px; height: 22px; }
h1 { font-size: 20px; margin: 0 0 2px; letter-spacing: .3px; }
.sub { color: #8b949e; font-size: 12.5px; }
.title { font-size: 13px; color: #8b949e; margin: 0 0 14px; }
label { display: block; font-size: 12px; color: #8b949e; margin-bottom: 7px; text-transform: uppercase; letter-spacing: .4px; }
.pw { position: relative; display: flex; align-items: center; }
input { width: 100%; background: #0d1117; color: #e6edf3; border: 1px solid #30363d; border-radius: 9px; padding: 13px 46px 13px 13px; font-size: 16px; line-height: 1.3; outline: none; -webkit-appearance: none; appearance: none; }
input:focus { border-color: #388bfd; box-shadow: 0 0 0 3px rgba(56,139,253,.18); }
.eye { position: absolute; right: 6px; top: 50%; transform: translateY(-50%); width: 38px; height: 38px; display: flex; align-items: center; justify-content: center; background: transparent; border: 0; border-radius: 7px; color: #8b949e; cursor: pointer; padding: 0; }
.eye:hover { background: #21262d; color: #e6edf3; }
.eye svg { width: 19px; height: 19px; }
button.submit { width: 100%; margin-top: 14px; cursor: pointer; border: 1px solid #2ea043; background: #238636; color: #fff; border-radius: 9px; padding: 13px 14px; font-size: 15px; font-weight: 600; -webkit-appearance: none; appearance: none; }
button.submit:hover { background: #2ea043; }
button.submit:active { background: #1f7a32; }
.err { display: flex; align-items: center; gap: 8px; margin-top: 14px; padding: 10px 12px; border: 1px solid #da3633; background: rgba(248,81,73,.10); color: #ff7b72; border-radius: 9px; font-size: 13px; }
.foot { margin-top: 16px; text-align: center; color: #6e7681; font-size: 12px; }
@media (max-width: 360px) { .card { padding: 22px 16px 18px; border-radius: 12px; } h1 { font-size: 18px; } }
</style>
</head>
<body>
<main class="card">
  <div class="brand">
    <div class="logo" aria-hidden="true">
      <svg viewBox="0 0 24 24" fill="none" stroke="#58a6ff" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
        <rect x="4" y="10" width="16" height="10" rx="2.5"></rect>
        <path d="M8 10V7a4 4 0 0 1 8 0v3"></path>
        <circle cx="12" cy="15" r="1.4" fill="#58a6ff" stroke="none"></circle>
      </svg>
    </div>
    <div>
      <h1>SamXrayTV</h1>
      <div class="sub">VLESS-клиент для телевизора</div>
    </div>
  </div>
  <p class="title">Введите пароль панели, чтобы продолжить</p>
  <form method="post" action="/auth" autocomplete="off" novalidate>
    <input type="hidden" name="next" value="{{.Next}}">
    <label for="password">Пароль</label>
    <div class="pw">
      <input id="password" name="password" type="password" autocomplete="current-password" autocapitalize="off" autocorrect="off" spellcheck="false" autofocus{{if .Error}} aria-invalid="true"{{end}} required>
      <button class="eye" type="button" id="eye" aria-label="Показать пароль" onclick="togglePw()">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12z"></path><circle cx="12" cy="12" r="3"></circle></svg>
      </button>
    </div>
    {{if .Error}}<div class="err" role="alert">{{.Error}}</div>{{end}}
    <button class="submit" type="submit">Войти</button>
  </form>
  <div class="foot">Доступ только для владельца панели</div>
</main>
<script>
function togglePw() {
  var input = document.getElementById('password');
  input.type = input.type === 'password' ? 'text' : 'password';
  input.focus();
}
</script>
</body>
</html>
`))

type authPageData struct {
	Next  string
	Error string
}

func (a *App) renderAuthPage(w http.ResponseWriter, r *http.Request, next, errMsg string, code int) {
	if !safeNextPath(next) {
		next = "/"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(code)
	_ = authPageTmpl.Execute(w, authPageData{Next: next, Error: errMsg})
}

// handleAuthPage serves the styled login form (GET) and validates the
// submitted password (POST), issuing the same HttpOnly session cookie as the
// Basic path.
func (a *App) handleAuthPage(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		next := r.URL.Query().Get("next")
		if !safeNextPath(next) {
			next = "/"
		}
		if a.authorized(w, r) {
			http.Redirect(w, r, next, http.StatusSeeOther)
			return
		}
		a.renderAuthPage(w, r, next, "", http.StatusOK)
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, maxAuthBodyBytes)
		if err := r.ParseForm(); err != nil {
			a.renderAuthPage(w, r, "/", "Неверный запрос", http.StatusBadRequest)
			return
		}
		next := r.PostForm.Get("next")
		if !safeNextPath(next) {
			next = "/"
		}
		pass, ok := a.panelPassword()
		if !ok {
			a.renderAuthPage(w, r, next, "Панель не настроена: нет файла panel.pass", http.StatusServiceUnavailable)
			return
		}
		if !equalSecret(r.PostForm.Get("password"), pass) {
			a.renderAuthPage(w, r, next, "Неверный пароль", http.StatusUnauthorized)
			return
		}
		a.setPanelCookie(w, pass)
		http.Redirect(w, r, next, http.StatusSeeOther)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleLogout clears the session cookie and returns to the login page.
func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     panelCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  unixEpoch,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/auth", http.StatusSeeOther)
}
