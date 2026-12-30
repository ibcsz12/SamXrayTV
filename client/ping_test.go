package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPingViaProxy(t *testing.T) {
	checkLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	checkSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { _ = checkSrv.Serve(checkLn) }()
	defer checkSrv.Close()

	socksAddr, stopSocks := miniSOCKS5Proxy(t, checkLn.Addr().String())
	defer stopSocks()
	httpAddr, stopHTTP := miniHTTPProxy(t, fmt.Sprint(checkLn.Addr().(*net.TCPAddr).Port))
	defer stopHTTP()

	meta, err := parseManualLinks("socks5://"+socksAddr+"#S\nhttp://"+httpAddr+"#H\n", "")
	if err != nil {
		t.Fatalf("parse manual: %v", err)
	}
	oldURL := pingURL
	pingURL = "http://check.invalid/generate_204"
	defer func() { pingURL = oldURL }()

	res := pingServersViaProxy(meta.Servers, []int{0, 1}, nil)
	for i := 0; i < 2; i++ {
		key := fmt.Sprint(i)
		if res[key] < 1 {
			t.Fatalf("server %d (%s): ping %d (%+v)", i, meta.Servers[i].Protocol, res[key], res)
		}
	}
	// Single-index ping returns only that index.
	one := pingServersViaProxy(meta.Servers, []int{1}, nil)
	if len(one) != 1 || one["1"] < 1 {
		t.Fatalf("single ping: %+v", one)
	}
}

func TestPingModeAPI(t *testing.T) {
	a := newTestApp(t)
	if got := a.statusLocked().PingMode; got != "proxy" {
		t.Fatalf("default ping mode = %q, want proxy", got)
	}
	post := func(mode string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"mode": mode})
		req := httptest.NewRequest(http.MethodPost, "/api/pingmode", strings.NewReader(string(body)))
		rec := httptest.NewRecorder()
		a.handlePingMode(rec, req)
		return rec
	}
	rec := post("tcp")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var st statusResp
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.PingMode != "tcp" {
		t.Fatalf("ping mode = %q, want tcp", st.PingMode)
	}
	raw, err := os.ReadFile(filepath.Join(a.dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"pingMode": "tcp"`) {
		t.Fatalf("pingMode not persisted: %s", raw)
	}
	// Unknown values fall back to the proxy default.
	rec = post("garbage")
	if rec.Code != http.StatusOK {
		t.Fatalf("garbage status %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.PingMode != "proxy" {
		t.Fatalf("garbage mode = %q, want proxy", st.PingMode)
	}
	// GET is rejected.
	req := httptest.NewRequest(http.MethodGet, "/api/pingmode", nil)
	rec = httptest.NewRecorder()
	a.handlePingMode(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status %d", rec.Code)
	}
}

func TestPingTCPStillWorks(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = io.Copy(io.Discard, c)
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	meta, err := parseManualLinks(fmt.Sprintf("socks5://127.0.0.1:%d#S\n", port), "")
	if err != nil {
		t.Fatal(err)
	}
	res := pingServersTCP(meta.Servers, []int{0}, nil)
	if res["0"] < 1 {
		t.Fatalf("tcp ping: %+v", res)
	}
}

func TestPingStream(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	a := newTestApp(t)
	a.state.PingMode = "tcp"
	a.meta.Servers = []Server{
		{Name: "live", Address: "127.0.0.1", Port: port, Protocol: "socks5"},
		{Name: "dead", Address: "127.0.0.1", Port: 1, Protocol: "socks5"},
	}
	body := `{"index":-1,"stream":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/ping", strings.NewReader(body))
	rec := httptest.NewRecorder()
	a.handlePing(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("content-type %q", ct)
	}
	seen := map[int]int64{}
	done := false
	for _, line := range strings.Split(strings.TrimSpace(rec.Body.String()), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("bad line %q: %v", line, err)
		}
		if ev["done"] == true {
			done = true
			continue
		}
		seen[int(ev["i"].(float64))] = int64(ev["ms"].(float64))
	}
	if !done {
		t.Fatal("missing done event")
	}
	if seen[0] < 1 || len(seen) != 2 {
		t.Fatalf("stream events: %+v", seen)
	}
	if seen[1] >= 0 {
		t.Fatalf("dead server should be -1, got %d", seen[1])
	}
}
