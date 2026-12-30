package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testAuthApp(t *testing.T, pass string) *App {
	t.Helper()
	dir := t.TempDir()
	if pass != "" {
		if err := os.WriteFile(filepath.Join(dir, panelPasswordFile), []byte(pass+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return newApp(dir, "127.0.0.1:0", true)
}

func authRequest(app *App, method, path, user, pass string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	return rec
}

func authFormRequest(app *App, next, pass string, cookie *http.Cookie) *httptest.ResponseRecorder {
	form := url.Values{}
	form.Set("password", pass)
	form.Set("next", next)
	req := httptest.NewRequest(http.MethodPost, "/auth", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	return rec
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == panelCookieName {
			return c
		}
	}
	return nil
}

func TestPanelAuthFlow(t *testing.T) {
	app := testAuthApp(t, "s3cret-pass")

	// /healthz is open and carries no state.
	rec := authRequest(app, http.MethodGet, "/healthz", "", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", rec.Code)
	}
	var health map[string]bool
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil || !health["ok"] {
		t.Fatalf("healthz body = %q, want {\"ok\":true}", rec.Body.String())
	}

	// Unauthenticated page requests redirect to the styled login page and
	// never send a Basic challenge header (no browser popup).
	rec = authRequest(app, http.MethodGet, "/", "", "", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("panel unauth status = %d, want 303", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != "" {
		t.Fatalf("panel redirect sent WWW-Authenticate %q, want none", got)
	}
	if got := rec.Header().Get("Location"); got != "/auth?next=%2F" {
		t.Fatalf("panel redirect Location = %q, want /auth?next=%%2F", got)
	}

	// API stays JSON 401 without a challenge header.
	rec = authRequest(app, http.MethodGet, "/api/status", "", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("api unauth status = %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != "" {
		t.Fatalf("api 401 sent WWW-Authenticate %q, want none", got)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("api 401 Content-Type = %q, want JSON", ct)
	}

	// Login page is public, mobile-ready and posts back to /auth.
	rec = authRequest(app, http.MethodGet, "/auth?next=%2F%3Fx%3D1", "", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth page status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`name="viewport"`, `name="password"`, `action="/auth"`, `value="/?x=1"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("auth page missing %q", want)
		}
	}

	// Wrong password is rejected without issuing a cookie.
	rec = authFormRequest(app, "/", "wrong", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want 401", rec.Code)
	}
	if c := sessionCookie(rec); c != nil && c.Value != "" {
		t.Fatalf("wrong password issued cookie %q", c.Value)
	}
	if !strings.Contains(rec.Body.String(), "Неверный пароль") {
		t.Fatal("wrong password page did not show an error")
	}

	// Basic auth still works for curl and sets the HttpOnly cookie.
	rec = authRequest(app, http.MethodGet, "/", "admin", "s3cret-pass", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("panel Basic auth status = %d, want 200", rec.Code)
	}
	cookie := sessionCookie(rec)
	if cookie == nil || cookie.Value == "" {
		t.Fatal("Basic auth response did not set session cookie")
	}
	if !cookie.HttpOnly {
		t.Fatal("session cookie is not HttpOnly")
	}
	if cookie.MaxAge <= 0 {
		t.Fatalf("session cookie MaxAge = %d, want persistent", cookie.MaxAge)
	}

	// Form login issues the cookie and redirects to the safe next path.
	rec = authFormRequest(app, "/?server=2", "s3cret-pass", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("form login status = %d, want 303", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/?server=2" {
		t.Fatalf("form login Location = %q, want /?server=2", got)
	}
	loginCookie := sessionCookie(rec)
	if loginCookie == nil || loginCookie.Value == "" {
		t.Fatal("form login did not set session cookie")
	}
	if !loginCookie.HttpOnly || loginCookie.MaxAge <= 0 {
		t.Fatalf("form cookie flags HttpOnly=%v MaxAge=%d", loginCookie.HttpOnly, loginCookie.MaxAge)
	}

	// Open redirect attempts fall back to /.
	for _, bad := range []string{"//evil.example/x", "https://evil.example/", "/\\evil.example"} {
		rec = authFormRequest(app, bad, "s3cret-pass", nil)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("next=%q status = %d, want 303", bad, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != "/" {
			t.Fatalf("next=%q Location = %q, want /", bad, got)
		}
	}

	// Cookie alone is enough for the API and panel without Basic auth.
	if rec = authRequest(app, http.MethodGet, "/api/status", "", "", cookie); rec.Code != http.StatusOK {
		t.Fatalf("api with cookie status = %d, want 200", rec.Code)
	}
	if rec = authRequest(app, http.MethodGet, "/", "", "", cookie); rec.Code != http.StatusOK {
		t.Fatalf("panel with cookie status = %d, want 200", rec.Code)
	}
	// An already logged-in visit to /auth goes straight to the panel.
	rec = authRequest(app, http.MethodGet, "/auth", "", "", cookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("auth page with cookie = %d %q, want 303 /", rec.Code, rec.Header().Get("Location"))
	}
	if rec = authRequest(app, http.MethodGet, "/api/status", "", "", &http.Cookie{Name: panelCookieName, Value: "bogus"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("api with bogus cookie status = %d, want 401", rec.Code)
	}
	if rec = authRequest(app, http.MethodGet, "/api/status", "admin", "wrong", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("api with wrong Basic status = %d, want 401", rec.Code)
	}

	// Logout clears the cookie and returns to /auth.
	rec = authRequest(app, http.MethodPost, "/auth/logout", "", "", cookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/auth" {
		t.Fatalf("logout = %d %q, want 303 /auth", rec.Code, rec.Header().Get("Location"))
	}
	cleared := sessionCookie(rec)
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("logout did not clear session cookie: %+v", cleared)
	}
}

func TestPanelPasswordRotationInvalidatesSession(t *testing.T) {
	app := testAuthApp(t, "old-pass")
	rec := authFormRequest(app, "/", "old-pass", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login status = %d, want 303", rec.Code)
	}
	cookie := sessionCookie(rec)
	if cookie == nil {
		t.Fatal("missing session cookie")
	}

	if err := os.WriteFile(filepath.Join(app.dir, panelPasswordFile), []byte("new-pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec = authRequest(app, http.MethodGet, "/api/status", "", "", cookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old cookie after rotation status = %d, want 401", rec.Code)
	}
	if rec = authFormRequest(app, "/", "old-pass", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old password after rotation status = %d, want 401", rec.Code)
	}
	if rec = authFormRequest(app, "/", "new-pass", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("new password status = %d, want 303", rec.Code)
	}
}

func TestPanelFailsClosedWithoutPasswordFile(t *testing.T) {
	app := testAuthApp(t, "")
	rec := authRequest(app, http.MethodGet, "/", "", "", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/auth?next=%2F" {
		t.Fatalf("panel without panel.pass = %d %q, want 303 /auth", rec.Code, rec.Header().Get("Location"))
	}
	if rec = authRequest(app, http.MethodGet, "/api/status", "admin", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("api without panel.pass status = %d, want 401", rec.Code)
	}
	rec = authFormRequest(app, "/", "", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("login without panel.pass status = %d, want 503", rec.Code)
	}
	if c := sessionCookie(rec); c != nil && c.Value != "" {
		t.Fatal("login without panel.pass issued a cookie")
	}
	if rec = authRequest(app, http.MethodGet, "/healthz", "", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("healthz without panel.pass status = %d, want 200", rec.Code)
	}
}
