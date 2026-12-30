package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeSplitDomains(t *testing.T) {
	got, err := normalizeSplitDomains([]string{
		"https://YouTube.com/watch?v=1",
		"*.netflix.com",
		"youtube.com",
		"cdn.example.com:443",
		"# comment",
		"",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"cdn.example.com", "netflix.com", "youtube.com"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("domains = %v, want %v", got, want)
	}

	bad := [][]string{
		{"not a domain"},
		{"-bad.example.com"},
		{"https://"},
		{"bad..example.com"},
	}
	for _, in := range bad {
		if _, err := normalizeSplitDomains(in); err == nil {
			t.Fatalf("normalizeSplitDomains(%v) should fail", in)
		}
	}
}

func TestNormalizeSplitIPs(t *testing.T) {
	got, err := normalizeSplitIPs([]string{
		"203.0.113.7",
		"198.51.100.9/24",
		"203.0.113.7/32",
		"# skip",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"198.51.100.0/24", "203.0.113.7/32"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ips = %v, want %v", got, want)
	}

	for _, in := range [][]string{{"999.1.1.1"}, {"2001:db8::1"}, {"10.0.0.0/33"}, {"garbage"}} {
		if _, err := normalizeSplitIPs(in); err == nil {
			t.Fatalf("normalizeSplitIPs(%v) should fail", in)
		}
	}
}

func TestResolveBypass(t *testing.T) {
	orig := splitLookupHost
	defer func() { splitLookupHost = orig }()
	splitLookupHost = func(ctx context.Context, host string) ([]string, error) {
		switch host {
		case "youtube.com":
			return []string{"142.250.1.1", "142.250.1.2", "2a00:1450:4001::1"}, nil
		case "netflix.com":
			return []string{"142.250.1.1"}, nil
		default:
			return nil, context.DeadlineExceeded
		}
	}

	got := resolveBypass([]string{"netflix.com", "youtube.com", "dead.example.com"}, []string{"203.0.113.7/32"})
	want := "142.250.1.1/32,142.250.1.2/32,203.0.113.7/32"
	if strings.Join(got, ",") != want {
		t.Fatalf("bypass = %v, want %s", got, want)
	}
}

func TestSplitAPI(t *testing.T) {
	orig := splitLookupHost
	defer func() { splitLookupHost = orig }()
	splitLookupHost = func(ctx context.Context, host string) ([]string, error) {
		return []string{"142.250.1.1"}, nil
	}

	dir := t.TempDir()
	app := newApp(dir, "127.0.0.1:0", true)

	rec := httptest.NewRecorder()
	app.handleSplit(rec, httptest.NewRequest(http.MethodGet, "/api/split", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", rec.Code, rec.Body.String())
	}
	var sp splitResp
	if err := json.Unmarshal(rec.Body.Bytes(), &sp); err != nil {
		t.Fatal(err)
	}
	if sp.Enabled || len(sp.Domains) != 0 || len(sp.IPs) != 0 {
		t.Fatalf("initial split = %+v", sp)
	}

	body := `{"enabled":true,"domains":["youtube.com"],"ips":["203.0.113.7"]}`
	rec = httptest.NewRecorder()
	app.handleSplit(rec, httptest.NewRequest(http.MethodPost, "/api/split", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sp); err != nil {
		t.Fatal(err)
	}
	if !sp.Enabled || len(sp.Domains) != 1 || sp.Domains[0] != "youtube.com" {
		t.Fatalf("POST split = %+v", sp)
	}
	if len(sp.IPs) != 1 || sp.IPs[0] != "203.0.113.7/32" {
		t.Fatalf("POST ips = %+v", sp.IPs)
	}
	if len(sp.Bypass) != 2 || sp.Bypass[0] != "142.250.1.1/32" || sp.Bypass[1] != "203.0.113.7/32" {
		t.Fatalf("POST bypass = %+v", sp.Bypass)
	}

	// State must survive a restart.
	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved State
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.SplitEnabled || len(saved.SplitDomains) != 1 || len(saved.SplitIPs) != 1 {
		t.Fatalf("saved state = %+v", saved)
	}
	app2 := newApp(dir, "127.0.0.1:0", true)
	if !app2.state.SplitEnabled || app2.state.SplitDomains[0] != "youtube.com" {
		t.Fatalf("reloaded state = %+v", app2.state)
	}

	// Invalid input is rejected and leaves the saved config intact.
	rec = httptest.NewRecorder()
	app.handleSplit(rec, httptest.NewRequest(http.MethodPost, "/api/split", bytes.NewBufferString(`{"enabled":true,"domains":["bad domain"]}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad POST status = %d, want 400", rec.Code)
	}
	if !app.state.SplitEnabled || app.state.SplitDomains[0] != "youtube.com" {
		t.Fatalf("state changed after bad request: %+v", app.state)
	}
}

func TestSplitDisabledClearsBypass(t *testing.T) {
	app := newApp(t.TempDir(), "127.0.0.1:0", true)
	rec := httptest.NewRecorder()
	app.handleSplit(rec, httptest.NewRequest(http.MethodPost, "/api/split", strings.NewReader(`{"enabled":true,"domains":[],"ips":["203.0.113.7"]}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("enable status = %d: %s", rec.Code, rec.Body.String())
	}
	var sp splitResp
	_ = json.Unmarshal(rec.Body.Bytes(), &sp)
	if len(sp.Bypass) != 1 {
		t.Fatalf("enabled bypass = %v", sp.Bypass)
	}
	rec = httptest.NewRecorder()
	app.handleSplit(rec, httptest.NewRequest(http.MethodPost, "/api/split", strings.NewReader(`{"enabled":false,"domains":[],"ips":["203.0.113.7"]}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sp)
	if sp.Enabled || len(sp.Bypass) != 0 {
		t.Fatalf("disabled split = %+v", sp)
	}
}

func TestQRHandler(t *testing.T) {
	app := testAuthApp(t, "pass")
	rec := httptest.NewRecorder()
	app.handleQR(rec, httptest.NewRequest(http.MethodGet, "/api/qr?text=https%3A%2F%2Fexample.com%2Fsub", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("qr status = %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("content-type = %q", ct)
	}
	if rec.Body.Len() < 100 || !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG")) {
		t.Fatalf("qr body is not a PNG (%d bytes)", rec.Body.Len())
	}

	rec = httptest.NewRecorder()
	app.handleQR(rec, httptest.NewRequest(http.MethodGet, "/api/qr?text=", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty qr status = %d, want 400", rec.Code)
	}
}
