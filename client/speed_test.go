package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSpeedMeter(t *testing.T) {
	var m speedMeter

	// First running sample is only a baseline.
	if up, down := m.sample(1000, 5000, true); up != 0 || down != 0 {
		t.Fatalf("baseline = %v/%v, want 0/0", up, down)
	}

	// Move the sample timestamp back two seconds: 2 KB up, 4 KB down.
	m.mu.Lock()
	m.at = m.at.Add(-2 * time.Second)
	m.mu.Unlock()
	up, down := m.sample(3000, 9000, true)
	if up < 950 || up > 1050 {
		t.Fatalf("up rate = %v, want ~1000", up)
	}
	if down < 1950 || down > 2050 {
		t.Fatalf("down rate = %v, want ~2000", down)
	}

	// A second poll within 200ms reuses the last rates instead of spiking.
	if u, d := m.sample(3000, 9000, true); u != up || d != down {
		t.Fatalf("tight poll = %v/%v, want %v/%v", u, d, up, down)
	}

	// Counter reset (VPN restart) re-establishes the baseline.
	if u, d := m.sample(10, 20, true); u != 0 || d != 0 {
		t.Fatalf("reset = %v/%v, want 0/0", u, d)
	}

	// Stopped VPN reports zeros and drops the baseline.
	if u, d := m.sample(5000, 5000, false); u != 0 || d != 0 {
		t.Fatalf("stopped = %v/%v, want 0/0", u, d)
	}
}

func TestSpeedAPINotRunning(t *testing.T) {
	a := newTestApp(t)

	rec := httptest.NewRecorder()
	a.handleSpeed(rec, httptest.NewRequest(http.MethodGet, "/api/speed", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var sp speedResp
	if err := json.Unmarshal(rec.Body.Bytes(), &sp); err != nil {
		t.Fatal(err)
	}
	if sp.Running || sp.Up != 0 || sp.Down != 0 {
		t.Fatalf("stopped speed = %+v, want idle zeros", sp)
	}

	rec = httptest.NewRecorder()
	a.handleSpeed(rec, httptest.NewRequest(http.MethodPost, "/api/speed", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status %d, want 405", rec.Code)
	}
}

func TestXrayConfigEnablesTrafficStats(t *testing.T) {
	meta := &SubMeta{Servers: []Server{{
		Name: "node", Protocol: "vless", Address: "203.0.113.10", Port: 443,
		UUID: "11111111-1111-1111-1111-111111111111",
	}}}
	raw, err := buildXrayConfig(meta, -1, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg["stats"]; !ok {
		t.Fatalf("config has no stats section: %s", raw)
	}
	policy, _ := cfg["policy"].(map[string]any)
	system, _ := policy["system"].(map[string]any)
	if system["statsInboundUplink"] != true || system["statsInboundDownlink"] != true {
		t.Fatalf("policy.system stats flags missing: %s", raw)
	}
}
