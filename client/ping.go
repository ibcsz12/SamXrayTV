package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/xtls/xray-core/core"
	"golang.org/x/net/proxy"
)

// pingURL is the Happ-style "via proxy" probe target. Tests override it.
var pingURL = "https://www.gstatic.com/generate_204"

// proxyPingTimeout bounds one probe attempt (HTTP GET through a temporary
// loopback SOCKS inbound). Tests may lower it.
var proxyPingTimeout = 4 * time.Second

// proxyPingConcurrency caps how many loopback SOCKS probes run at once. The TV
// is a weak ARM box; each probe holds a transport through the same xray core.
var proxyPingConcurrency = 32

// normalizePingMode keeps the Happ-style proxy GET probe as the default; only
// an explicit "tcp" opts out.
func normalizePingMode(m string) string {
	if m == "tcp" {
		return "tcp"
	}
	return "proxy"
}

// pingServersTCP probes each server with a direct TCP dial and reports each
// result through emit as soon as it lands (emit may be nil).
func pingServersTCP(servers []Server, indexes []int, emit func(int, int64)) map[string]int64 {
	res := make(map[string]int64, len(indexes))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	report := func(idx int, ms int64) {
		mu.Lock()
		res[strconv.Itoa(idx)] = ms
		mu.Unlock()
		if emit != nil {
			emit(idx, ms)
		}
	}
	for _, idx := range indexes {
		if idx < 0 || idx >= len(servers) {
			continue
		}
		wg.Add(1)
		go func(idx int, srv Server) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(srv.Address, strconv.Itoa(srv.Port)), 1500*time.Millisecond)
			ms := int64(-1)
			if err == nil {
				ms = time.Since(start).Milliseconds()
				if ms < 1 {
					ms = 1
				}
				_ = conn.Close()
			}
			report(idx, ms)
		}(idx, servers[idx])
	}
	wg.Wait()
	return res
}

type proxyPingPlan struct {
	idx  int
	port int
}

func freeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// pingOneViaSocks runs Happ's "double" probe: two sequential GETs through the
// server's SOCKS inbound with keep-alive disabled, best result wins.
func pingOneViaSocks(socksAddr string) int64 {
	dialer, err := proxy.SOCKS5("tcp", socksAddr, nil, &net.Dialer{Timeout: proxyPingTimeout})
	if err != nil {
		return -1
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialer.Dial(network, addr)
		},
		DisableKeepAlives:   true,
		ForceAttemptHTTP2:   false,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: proxyPingTimeout,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: proxyPingTimeout}
	best := int64(-1)
	for attempt := 0; attempt < 2; attempt++ {
		start := time.Now()
		resp, gerr := client.Get(pingURL)
		if gerr != nil {
			took := time.Since(start)
			transport.CloseIdleConnections()
			// A fast failure (refused/invalid) can be retried; a full timeout
			// means the node is down and a second 4s wait helps nobody.
			if took > time.Second {
				break
			}
			continue
		}
		elapsed := time.Since(start).Milliseconds()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		transport.CloseIdleConnections()
		if resp.StatusCode >= 200 && resp.StatusCode < 400 {
			if elapsed < 1 {
				elapsed = 1
			}
			best = elapsed
			break
		}
	}
	return best
}

// pingServersViaProxy boots one temporary xray instance containing a loopback
// SOCKS inbound per server bound by routing rules to that server's outbound.
// Each probe then measures real "via proxy" latency to pingURL.
func pingServersViaProxy(servers []Server, indexes []int, emit func(int, int64)) map[string]int64 {
	res := make(map[string]int64, len(indexes))
	inbounds := make([]map[string]any, 0, len(indexes))
	outbounds := make([]map[string]any, 0, len(indexes))
	rules := make([]map[string]any, 0, len(indexes))
	plans := make([]proxyPingPlan, 0, len(indexes))
	for _, idx := range indexes {
		if idx < 0 || idx >= len(servers) {
			continue
		}
		s := servers[idx]
		tag := fmt.Sprintf("po-%d", idx)
		ob, err := buildOutbound(&s, tag)
		if err != nil {
			res[strconv.Itoa(idx)] = -1
			continue
		}
		port, err := freeLoopbackPort()
		if err != nil {
			res[strconv.Itoa(idx)] = -1
			continue
		}
		inTag := fmt.Sprintf("pi-%d", idx)
		inbounds = append(inbounds, map[string]any{
			"tag":      inTag,
			"listen":   "127.0.0.1",
			"port":     port,
			"protocol": "socks",
			"settings": map[string]any{"auth": "noauth", "udp": false},
		})
		outbounds = append(outbounds, ob)
		rules = append(rules, map[string]any{
			"type":        "field",
			"inboundTag":  []string{inTag},
			"outboundTag": tag,
		})
		plans = append(plans, proxyPingPlan{idx: idx, port: port})
	}
	if len(plans) == 0 {
		return res
	}
	cfg := map[string]any{
		"log":       map[string]any{"logLevel": "none"},
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"routing": map[string]any{
			"domainStrategy": "AsIs",
			"rules":          rules,
		},
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		for _, p := range plans {
			res[strconv.Itoa(p.idx)] = -1
		}
		return res
	}
	inst, err := core.StartInstance("json", raw)
	if err != nil {
		for _, p := range plans {
			res[strconv.Itoa(p.idx)] = -1
		}
		return res
	}
	defer inst.Close()

	var wg sync.WaitGroup
	var mu sync.Mutex
	sem := make(chan struct{}, proxyPingConcurrency)
	for _, p := range plans {
		wg.Add(1)
		go func(p proxyPingPlan) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ms := pingOneViaSocks("127.0.0.1:" + strconv.Itoa(p.port))
			mu.Lock()
			res[strconv.Itoa(p.idx)] = ms
			mu.Unlock()
			if emit != nil {
				emit(p.idx, ms)
			}
		}(p)
	}
	wg.Wait()
	return res
}
