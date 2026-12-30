package main

import (
	"net/http"
	"sync"
	"time"
)

// Inbound tags that carry user traffic through the tunnel. dns-in resolves
// against 1.1.1.1 over the direct outbound and is not VPN traffic.
var speedInboundTags = []string{"redirect-in", "socks-in", "http-in"}

type speedMeter struct {
	mu       sync.Mutex
	up       int64
	down     int64
	at       time.Time
	active   bool
	lastUp   float64
	lastDown float64
}

// sample converts cumulative byte counters into bytes per second using the
// delta since the previous call. A second poll arriving within 200ms returns
// the last rate instead of spiking on a tiny interval.
func (m *speedMeter) sample(up, down int64, running bool) (upRate, downRate float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !running {
		m.active = false
		m.lastUp, m.lastDown = 0, 0
		return 0, 0
	}
	now := time.Now()
	if !m.active || up < m.up || down < m.down {
		// First sample, VPN restart or a counter reset: establish baseline.
		m.up, m.down, m.at, m.active = up, down, now, true
		m.lastUp, m.lastDown = 0, 0
		return 0, 0
	}
	dt := now.Sub(m.at).Seconds()
	if dt < 0.2 {
		return m.lastUp, m.lastDown
	}
	m.lastUp = float64(up-m.up) / dt
	m.lastDown = float64(down-m.down) / dt
	m.up, m.down, m.at = up, down, now
	return m.lastUp, m.lastDown
}

func (a *App) trafficTotals() (up, down int64, running bool) {
	a.mu.Lock()
	inst := a.inst
	a.mu.Unlock()
	if inst == nil || inst.Stats == nil {
		return 0, 0, false
	}
	for _, tag := range speedInboundTags {
		if c := inst.Stats.GetCounter("inbound>>>" + tag + ">>>traffic>>>uplink"); c != nil {
			up += c.Value()
		}
		if c := inst.Stats.GetCounter("inbound>>>" + tag + ">>>traffic>>>downlink"); c != nil {
			down += c.Value()
		}
	}
	return up, down, true
}

type speedResp struct {
	Running   bool    `json:"running"`
	Up        float64 `json:"up"`
	Down      float64 `json:"down"`
	UpTotal   int64   `json:"upTotal"`
	DownTotal int64   `json:"downTotal"`
}

func (a *App) currentSpeed() speedResp {
	up, down, running := a.trafficTotals()
	upRate, downRate := a.speed.sample(up, down, running)
	if !running {
		return speedResp{Running: false}
	}
	return speedResp{Running: true, Up: upRate, Down: downRate, UpTotal: up, DownTotal: down}
}

func (a *App) handleSpeed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET only"})
		return
	}
	writeJSON(w, http.StatusOK, a.currentSpeed())
}
