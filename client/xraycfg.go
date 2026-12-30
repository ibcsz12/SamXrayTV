package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
)

const (
	redirectPort   = 12345
	dnsInboundPort = 12353
	socksPort      = 10808
	httpProxyPort  = 10809
	dnsServerIP    = "1.1.1.1"
	dnsServerPort  = 53
	probeURL       = "https://www.gstatic.com/generate_204"
)

// Tests that boot a real xray instance on a busy host override these.
var (
	xrayRedirectPort   = redirectPort
	xrayDNSInboundPort = dnsInboundPort
	xraySocksPort      = socksPort
	xrayHTTPProxyPort  = httpProxyPort
)

func buildXrayConfig(meta *SubMeta, selected int, dir string) ([]byte, error) {
	if len(meta.Servers) == 0 {
		return nil, errors.New("нет серверов в подписке")
	}
	if selected < 0 || selected >= len(meta.Servers) {
		selected = -1
	}

	inbounds := []map[string]any{
		{
			"tag":      "redirect-in",
			"listen":   "127.0.0.1",
			"port":     xrayRedirectPort,
			"protocol": "dokodemo-door",
			"settings": map[string]any{
				"network":        "tcp,udp",
				"followRedirect": true,
			},
			"sniffing": map[string]any{
				"enabled":      true,
				"destOverride": []string{"http", "tls"},
			},
		},
		{
			"tag":      "dns-in",
			"listen":   "127.0.0.1",
			"port":     xrayDNSInboundPort,
			"protocol": "dokodemo-door",
			"settings": map[string]any{
				"address": dnsServerIP,
				"port":    dnsServerPort,
				"network": "tcp,udp",
			},
		},
		{
			"tag":      "socks-in",
			"listen":   "127.0.0.1",
			"port":     xraySocksPort,
			"protocol": "socks",
			"settings": map[string]any{
				"auth": "noauth",
				"udp":  true,
			},
		},
		{
			"tag":      "http-in",
			"listen":   "127.0.0.1",
			"port":     xrayHTTPProxyPort,
			"protocol": "http",
		},
	}

	outbounds := make([]map[string]any, 0, len(meta.Servers)+2)
	selectors := make([]string, 0, len(meta.Servers))
	selectedTag := ""
	for i := range meta.Servers {
		s := &meta.Servers[i]
		tag := s.Tag
		if tag == "" {
			tag = fmt.Sprintf("srv-%d", i)
		}
		ob, err := buildOutbound(s, tag)
		if err != nil {
			// A subscription mixes transports; one unsupported node must not take
			// the whole outbound list down. Keep its index addressable for errors.
			if i == selected {
				return nil, fmt.Errorf("%s: %w", s.Name, err)
			}
			continue
		}
		selectors = append(selectors, tag)
		outbounds = append(outbounds, ob)
		if i == selected {
			selectedTag = tag
		}
	}
	if len(selectors) == 0 {
		return nil, errors.New("в подписке нет поддерживаемых серверов")
	}
	if selected >= 0 && selectedTag == "" {
		return nil, fmt.Errorf("сервер #%d не поддерживается", selected)
	}
	outbounds = append(outbounds,
		map[string]any{"tag": "direct", "protocol": "freedom", "settings": map[string]any{}},
		map[string]any{"tag": "block", "protocol": "blackhole", "settings": map[string]any{}},
	)

	// Only dns-in and private ranges use the direct outbound. Any other internet
	// destination routed direct would hit the OUTPUT REDIRECT into redirect-in
	// and loop back into xray until RLIMIT_NOFILE is exhausted.
	rules := []map[string]any{
		{"type": "field", "inboundTag": []string{"dns-in"}, "outboundTag": "direct"},
		{"type": "field", "domain": []string{"geosite:category-ads-all"}, "outboundTag": "block"},
		{"type": "field", "ip": []string{"geoip:private"}, "outboundTag": "direct"},
	}

	routing := map[string]any{
		"domainStrategy": "AsIs",
	}

	cfg := map[string]any{
		"log": map[string]any{
			"access":   "none",
			"error":    filepath.Join(dir, "xray.log"),
			"logLevel": "warning",
		},
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"routing":   routing,
		// Per-inbound byte counters feed the live speed meter on the home view.
		"stats": map[string]any{},
		"policy": map[string]any{
			"system": map[string]any{
				"statsInboundUplink":   true,
				"statsInboundDownlink": true,
			},
		},
	}

	if selected >= 0 {
		rules = append(rules, map[string]any{
			"type":        "field",
			"network":     "tcp,udp",
			"outboundTag": selectedTag,
		})
	} else {
		rules = append(rules, map[string]any{
			"type":        "field",
			"network":     "tcp,udp",
			"balancerTag": "proxy",
		})
		routing["balancers"] = []map[string]any{
			{
				"tag":      "proxy",
				"selector": selectors,
				"strategy": map[string]any{"type": "leastPing"},
			},
		}
		cfg["observatory"] = map[string]any{
			"subjectSelector":   selectors,
			"probeURL":          probeURL,
			"probeInterval":     "30s",
			"enableConcurrency": true,
		}
	}
	routing["rules"] = rules
	return json.MarshalIndent(cfg, "", "  ")
}

func defaultString(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func buildOutbound(s *Server, tag string) (map[string]any, error) {
	protocol := strings.ToLower(strings.TrimSpace(s.Protocol))
	if protocol == "" {
		protocol = "vless"
	}
	network := normalizeNetwork(s.Type)
	if network == "" {
		network = "tcp"
	}

	settings := map[string]any{
		"address": s.Address,
		"port":    s.Port,
	}
	switch protocol {
	case "vless":
		settings["id"] = s.UUID
		settings["encryption"] = defaultString(s.Encryption, "none")
		if s.Flow != "" && network == "tcp" {
			settings["flow"] = s.Flow
		}
	case "vmess":
		if s.UUID == "" {
			return nil, errors.New("vmess: нет UUID")
		}
		settings["id"] = s.UUID
		settings["security"] = defaultString(s.Encryption, "auto")
	case "trojan":
		if s.Password == "" {
			return nil, errors.New("trojan: нет пароля")
		}
		settings["password"] = s.Password
	case "shadowsocks":
		if s.Method == "" || s.Password == "" {
			return nil, errors.New("shadowsocks: нет метода или пароля")
		}
		settings["method"] = s.Method
		settings["password"] = s.Password
	case "socks":
		if s.Username != "" {
			settings["user"] = s.Username
			settings["pass"] = s.Password
		}
	case "http":
		if s.Username != "" {
			settings["user"] = s.Username
			settings["pass"] = s.Password
		}
	default:
		return nil, errors.New("неизвестный протокол: " + s.Protocol)
	}

	security := strings.ToLower(strings.TrimSpace(s.Security))
	if security == "" {
		security = "none"
	}
	if protocol == "shadowsocks" || protocol == "socks" {
		network = "tcp"
		security = "none"
	}
	if protocol == "http" && network != "tcp" {
		network = "tcp"
	}

	ss := map[string]any{
		"network":  network,
		"security": security,
	}
	switch security {
	case "tls":
		tls := map[string]any{}
		if s.SNI != "" {
			tls["serverName"] = s.SNI
		}
		if len(s.ALPN) > 0 {
			tls["alpn"] = s.ALPN
		}
		if s.Fingerprint != "" {
			tls["fingerprint"] = s.Fingerprint
		}
		if s.CertName != "" && net.ParseIP(s.SNI) != nil {
			tls["verifyPeerCertByName"] = s.CertName
		}
		ss["tlsSettings"] = tls
	case "reality":
		if s.PublicKey == "" {
			return nil, errors.New("reality: нет публичного ключа")
		}
		rs := map[string]any{}
		if s.SNI != "" {
			rs["serverName"] = s.SNI
		}
		if s.Fingerprint != "" {
			rs["fingerprint"] = s.Fingerprint
		}
		rs["publicKey"] = s.PublicKey
		if s.ShortID != "" {
			rs["shortId"] = s.ShortID
		}
		if s.SpiderX != "" {
			rs["spiderX"] = s.SpiderX
		}
		ss["realitySettings"] = rs
	case "none":
		ss["security"] = "none"
	default:
		return nil, errors.New("неизвестный security: " + s.Security)
	}

	switch network {
	case "ws":
		ws := map[string]any{"path": defaultString(s.Path, "/")}
		if s.Host != "" {
			ws["host"] = s.Host
		}
		ss["wsSettings"] = ws
	case "httpupgrade":
		hu := map[string]any{"path": defaultString(s.Path, "/")}
		if s.Host != "" {
			hu["host"] = s.Host
		}
		ss["httpupgradeSettings"] = hu
	case "grpc":
		gs := map[string]any{}
		if s.ServiceName != "" {
			gs["serviceName"] = s.ServiceName
		} else if s.Path != "" {
			gs["serviceName"] = s.Path
		}
		if strings.EqualFold(s.Mode, "multi") {
			gs["multiMode"] = true
		}
		ss["grpcSettings"] = gs
	case "xhttp":
		xs := map[string]any{
			"path": defaultString(s.Path, "/"),
			"mode": defaultString(s.XHTTPMode, "auto"),
		}
		host := s.Host
		if host == "" {
			host = s.Address
		}
		if host != "" {
			xs["host"] = host
		}
		if len(s.XHTTPExtra) > 0 {
			xs["extra"] = s.XHTTPExtra
		}
		ss["xhttpSettings"] = xs
	case "tcp":
	case "kcp":
		return nil, errors.New("транспорт kcp не поддерживается")
	default:
		return nil, errors.New("неизвестный транспорт: " + network)
	}
	ob := map[string]any{
		"tag":            tag,
		"protocol":       protocol,
		"settings":       settings,
		"streamSettings": ss,
	}
	return ob, nil
}

func serverIPs(servers []Server) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range servers {
		if net.ParseIP(s.Address) != nil && !seen[s.Address] {
			seen[s.Address] = true
			out = append(out, s.Address)
		}
	}
	return out
}
