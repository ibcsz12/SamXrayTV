package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func newTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	a := &App{dir: dir, noIptables: true, log: newLogBuf(dir)}
	a.state.Selected = -1
	return a
}

func TestSavedSubs(t *testing.T) {
	a := newTestApp(t)
	active := "https://example.invalid/active"
	other := "https://example.invalid/other"

	a.rememberSubLocked(active, "Active", 1700000000, 55)
	a.rememberSubLocked(other, "Other", 1700000100, 12)
	a.rememberSubLocked(active, "Active renamed", 1700000200, 54)

	if len(a.state.Subs) != 2 {
		t.Fatalf("want 2 subs, got %d", len(a.state.Subs))
	}
	s := a.state.Subs[0]
	if s.Title != "Active renamed" || s.Servers != 54 || s.UpdatedAt != 1700000200 {
		t.Fatalf("remember did not update existing entry: %+v", s)
	}

	a.state.SubURL = active
	a.state.Enabled = true
	a.meta = SubMeta{URL: active, Title: "Active", Servers: []Server{{Name: "n1"}}}
	cfgPath := filepath.Join(a.dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte("{}"), 0o666); err != nil {
		t.Fatal(err)
	}

	// Delete a passive subscription: the active one must stay untouched.
	rec := deleteSubHTTP(t, a, other)
	if rec.Code != http.StatusOK {
		t.Fatalf("passive delete status: %d", rec.Code)
	}
	var st statusResp
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Subs) != 1 || st.Subs[0].URL != active || st.SubURL != active {
		t.Fatalf("passive delete left wrong state: %+v", st)
	}
	if !st.Enabled {
		t.Fatalf("passive delete must not disable active VPN")
	}

	// Delete the active subscription: VPN stops and cached data is cleared.
	rec = deleteSubHTTP(t, a, active)
	if rec.Code != http.StatusOK {
		t.Fatalf("active delete status: %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Subs) != 0 || st.SubURL != "" || st.Enabled || len(st.Servers) != 0 {
		t.Fatalf("active delete left stale state: %+v", st)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("config.json should be removed, err=%v", err)
	}

	// Unknown URL returns 404, empty URL 400.
	if rec := deleteSubHTTP(t, a, other); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown delete status: %d", rec.Code)
	}
	if rec := deleteSubHTTP(t, a, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty delete status: %d", rec.Code)
	}
}

func deleteSubHTTP(t *testing.T, a *App, url string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]string{"url": url})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/sub/delete", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	a.handleSubDelete(rec, req)
	return rec
}
