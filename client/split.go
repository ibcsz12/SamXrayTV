package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxSplitEntries  = 256
	maxSplitIPs      = 512
	splitDNSTimeout  = 3 * time.Second
	splitRefreshEvery = 5 * time.Minute
)

// splitLookupHost is swapped in tests so bypass resolution never hits DNS.
var splitLookupHost = func(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

type splitResp struct {
	Enabled bool     `json:"enabled"`
	Domains []string `json:"domains"`
	IPs     []string `json:"ips"`
	Bypass  []string `json:"bypass"`
}

type splitReq struct {
	Enabled bool     `json:"enabled"`
	Domains []string `json:"domains"`
	IPs     []string `json:"ips"`
}

func normalizeDomainEntry(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "//") {
		return "", false
	}
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if strings.HasPrefix(s, "*.") {
		s = s[2:]
	}
	s = strings.TrimPrefix(s, ".")
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.TrimSuffix(s, ".")
	if s == "" || len(s) > 253 || net.ParseIP(s) != nil {
		return "", false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 {
			return "", false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' {
				return "", false
			}
		}
	}
	return s, true
}

func normalizeSplitDomains(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		d, ok := normalizeDomainEntry(raw)
		if !ok {
			return nil, errors.New("неверный домен: " + raw)
		}
		if seen[d] {
			continue
		}
		if len(out) >= maxSplitEntries {
			return nil, errors.New("слишком много доменов (максимум 256)")
		}
		seen[d] = true
		out = append(out, d)
	}
	sort.Strings(out)
	return out, nil
}

func normalizeSplitIPs(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		if !strings.Contains(raw, "/") {
			ip := net.ParseIP(raw)
			if ip == nil || ip.To4() == nil {
				return nil, errors.New("неверный IPv4-адрес: " + raw)
			}
			raw = ip.To4().String() + "/32"
		} else {
			_, ipnet, err := net.ParseCIDR(raw)
			if err != nil || ipnet.IP.To4() == nil {
				return nil, errors.New("неверная IPv4-подсеть: " + raw)
			}
			raw = ipnet.String()
		}
		if seen[raw] {
			continue
		}
		if len(out) >= maxSplitEntries {
			return nil, errors.New("слишком много IP/подсетей (максимум 256)")
		}
		seen[raw] = true
		out = append(out, raw)
	}
	sort.Strings(out)
	return out, nil
}

// resolveBypass turns configured CIDRs and domains into the IPv4 destination
// list that iptables must RETURN before the REDIRECT. The TV kernel has no
// xt_owner/xt_mark, so domain bypass is resolved to addresses here and
// refreshed periodically.
func resolveBypass(domains, ips []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ips)+len(domains))
	for _, cidr := range ips {
		if !seen[cidr] {
			seen[cidr] = true
			out = append(out, cidr)
		}
	}
	if len(domains) == 0 {
		sort.Strings(out)
		return out
	}

	ctx, cancel := context.WithTimeout(context.Background(), splitDNSTimeout)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for _, d := range domains {
		d := d
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			addrs, err := splitLookupHost(ctx, d)
			if err != nil {
				return
			}
			mu.Lock()
			for _, a := range addrs {
				ip := net.ParseIP(a)
				if ip == nil || ip.To4() == nil {
					continue
				}
				key := ip.To4().String() + "/32"
				if !seen[key] && len(out) < maxSplitIPs {
					seen[key] = true
					out = append(out, key)
				}
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Strings(out)
	return out
}

func (a *App) splitStateLocked() splitResp {
	return splitResp{
		Enabled: a.state.SplitEnabled,
		Domains: append([]string{}, a.state.SplitDomains...),
		IPs:     append([]string{}, a.state.SplitIPs...),
		Bypass:  append([]string{}, a.splitBypass...),
	}
}

func (a *App) handleSplit(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		resp := a.splitStateLocked()
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, resp)
	case http.MethodPost:
		var req splitReq
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
			return
		}
		domains, err := normalizeSplitDomains(req.Domains)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		ips, err := normalizeSplitIPs(req.IPs)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var bypass []string
		if req.Enabled {
			bypass = resolveBypass(domains, ips)
		}

		a.mu.Lock()
		a.state.SplitEnabled = req.Enabled
		a.state.SplitDomains = domains
		a.state.SplitIPs = ips
		a.saveStateLocked()
		if a.inst != nil && !a.noIptables {
			if err := applyIPTables(serverIPs(a.meta.Servers), bypass); err != nil {
				a.lastErr = "split tunnel: " + err.Error()
				a.log.Logf("split tunnel: iptables: %v", err)
				resp := a.splitStateLocked()
				a.mu.Unlock()
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "iptables: " + err.Error(), "split": resp})
				return
			}
			a.splitBypass = bypass
			a.log.Logf("split tunnel: сохранено, обход=%d адресов, вкл=%v", len(bypass), req.Enabled)
		} else {
			a.splitBypass = bypass
			a.log.Logf("split tunnel: сохранено, вкл=%v, доменов=%d, ip=%d", req.Enabled, len(domains), len(ips))
		}
		resp := a.splitStateLocked()
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, resp)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST only"})
	}
}

// splitLoop keeps resolved domain addresses in sync while the VPN is running.
func (a *App) splitLoop() {
	t := time.NewTicker(splitRefreshEvery)
	defer t.Stop()
	for range t.C {
		a.refreshSplitOnce()
	}
}

func (a *App) refreshSplitOnce() {
	a.mu.Lock()
	if a.inst == nil || a.noIptables || !a.state.SplitEnabled || len(a.state.SplitDomains) == 0 {
		a.mu.Unlock()
		return
	}
	domains := append([]string{}, a.state.SplitDomains...)
	ips := append([]string{}, a.state.SplitIPs...)
	prev := strings.Join(a.splitBypass, ",")
	a.mu.Unlock()

	bypass := resolveBypass(domains, ips)
	if strings.Join(bypass, ",") == prev {
		return
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inst == nil || a.noIptables || !a.state.SplitEnabled {
		return
	}
	if err := applyIPTables(serverIPs(a.meta.Servers), bypass); err != nil {
		a.log.Logf("split tunnel: обновление iptables: %v", err)
		return
	}
	a.splitBypass = bypass
	a.log.Logf("split tunnel: обновлён обход, адресов=%d", len(bypass))
}
