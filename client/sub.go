package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Server struct {
	Tag         string          `json:"tag"`
	Name        string          `json:"name"`
	Protocol    string          `json:"protocol"`
	Hostname    string          `json:"hostname"`
	Address     string          `json:"address"`
	Port        int             `json:"port"`
	UUID        string          `json:"uuid,omitempty"`
	Flow        string          `json:"flow,omitempty"`
	Encryption  string          `json:"encryption,omitempty"`
	Security    string          `json:"security"`
	Type        string          `json:"type"`
	SNI         string          `json:"sni,omitempty"`
	ALPN        []string        `json:"alpn,omitempty"`
	Fingerprint string          `json:"fingerprint,omitempty"`
	PublicKey   string          `json:"publicKey,omitempty"`
	ShortID     string          `json:"shortId,omitempty"`
	SpiderX     string          `json:"spiderX,omitempty"`
	Path        string          `json:"path,omitempty"`
	Host        string          `json:"host,omitempty"`
	ServiceName string          `json:"serviceName,omitempty"`
	Mode        string          `json:"mode,omitempty"`
	XHTTPMode   string          `json:"xhttpMode,omitempty"`
	XHTTPExtra  json.RawMessage `json:"xhttpExtra,omitempty"`
	CertName    string          `json:"certName,omitempty"`
	Username    string          `json:"username,omitempty"`
	Password    string          `json:"password,omitempty"`
	Method      string          `json:"method,omitempty"`
}

type SubMeta struct {
	URL        string   `json:"url"`
	Title      string   `json:"title"`
	Expire     int64    `json:"expire"`
	Upload     int64    `json:"upload"`
	Download   int64    `json:"download"`
	Total      int64    `json:"total"`
	WebPage    string   `json:"webpage"`
	SupportURL string   `json:"supportURL"`
	Announce   string   `json:"announce"`
	Servers    []Server `json:"servers"`
	UpdatedAt  int64    `json:"updatedAt"`
}

func subUA() string {
	// Plain client UA: panels that gate device slots on Happ/X-HWID headers return a raw
	// vless list here instead of vendor JSON, so the TV does not burn a device slot.
	return "v2rayN/7.0"
}

func fetchSubscription(subURL string) (*SubMeta, error) {
	req, err := http.NewRequest(http.MethodGet, subURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", subUA())
	req.Header.Set("Connection", "close")
	req.Header.Set("Accept", "*/*")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("сервер вернул HTTP %d", resp.StatusCode)
	}
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		if zr, zerr := gzip.NewReader(bytes.NewReader(raw)); zerr == nil {
			if unz, uerr := io.ReadAll(io.LimitReader(zr, 8<<20)); uerr == nil {
				raw = unz
			}
			zr.Close()
		}
	}
	body := strings.TrimSpace(string(raw))
	if !strings.Contains(body, "://") {
		if dec, derr := decodeBase64Flexible(body); derr == nil && strings.Contains(dec, "://") {
			body = dec
		}
	}

	meta := &SubMeta{
		URL:        subURL,
		UpdatedAt:  time.Now().Unix(),
		Title:      decodeMaybeBase64(resp.Header.Get("profile-title")),
		WebPage:    resp.Header.Get("profile-web-page-url"),
		SupportURL: resp.Header.Get("support-url"),
		Announce:   decodeMaybeBase64(resp.Header.Get("announce")),
	}
	parseUserInfo(resp.Header.Get("subscription-userinfo"), meta)

	meta.Servers = parseServerLines(body)
	if len(meta.Servers) == 0 {
		return nil, errors.New("в ответе нет ни одного поддерживаемого конфига")
	}
	finalizeServers(meta.Servers)
	return meta, nil
}

func parseServerLines(body string) []Server {
	var out []Server
	seen := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		s, err := parseProxyLink(line)
		if err != nil || s == nil {
			continue
		}
		key := s.Protocol + "|" + s.Address + ":" + strconv.Itoa(s.Port) + "|" + s.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, *s)
	}
	return out
}

func parseProxyLink(line string) (*Server, error) {
	low := strings.ToLower(strings.TrimSpace(line))
	switch {
	case strings.HasPrefix(low, "vless://"):
		return parseVLESS(line)
	case strings.HasPrefix(low, "vmess://"):
		return parseVMess(line)
	case strings.HasPrefix(low, "trojan://"):
		return parseTrojan(line)
	case strings.HasPrefix(low, "ss://"):
		return parseShadowsocks(line)
	case strings.HasPrefix(low, "socks5://"), strings.HasPrefix(low, "socks://"),
		strings.HasPrefix(low, "socks5h://"), strings.HasPrefix(low, "socks4://"),
		strings.HasPrefix(low, "socks4a://"):
		return parseSocks(line)
	case strings.HasPrefix(low, "http://"), strings.HasPrefix(low, "https://"):
		return parseHTTPProxy(line)
	}
	return nil, errors.New("неподдерживаемая ссылка")
}

func parseManualLinks(text, name string) (*SubMeta, error) {
	var servers []Server
	seen := map[string]bool{}
	lines := strings.Split(text, "\n")
	for i, raw := range lines {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		s, err := parseProxyLink(line)
		if err != nil {
			return nil, fmt.Errorf("строка %d: %w", i+1, err)
		}
		if s == nil {
			return nil, fmt.Errorf("строка %d: неподдерживаемая ссылка", i+1)
		}
		key := s.Protocol + "|" + s.Address + ":" + strconv.Itoa(s.Port) + "|" + s.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		servers = append(servers, *s)
	}
	if len(servers) == 0 {
		return nil, errors.New("нет ссылок для добавления")
	}
	finalizeServers(servers)
	title := strings.TrimSpace(name)
	if title == "" {
		title = servers[0].Name
	}
	return &SubMeta{Title: title, UpdatedAt: time.Now().Unix(), Servers: servers}, nil
}

func finalizeServers(servers []Server) {
	for i := range servers {
		servers[i].Tag = fmt.Sprintf("srv-%d", i)
	}
	discoverCerts(servers)
}

func decodeMaybeBase64(s string) string {
	if strings.HasPrefix(s, "base64:") {
		if dec, err := decodeBase64Flexible(strings.TrimPrefix(s, "base64:")); err == nil {
			return dec
		}
	}
	return s
}

func decodeBase64Flexible(s string) (string, error) {
	s = strings.TrimSpace(s)
	clean := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(clean); err == nil {
			return string(b), nil
		}
	}
	return "", errors.New("not base64")
}

func parseUserInfo(h string, meta *SubMeta) {
	for _, part := range strings.Split(h, ";") {
		part = strings.TrimSpace(part)
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(kv[1]), 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(kv[0]) {
		case "expire":
			meta.Expire = v
		case "upload":
			meta.Upload = v
		case "download":
			meta.Download = v
		case "total":
			meta.Total = v
		}
	}
}

func normalizeNetwork(n string) string {
	n = strings.ToLower(strings.TrimSpace(n))
	switch n {
	case "", "raw", "tcp":
		return "tcp"
	case "ws", "websocket":
		return "ws"
	case "grpc":
		return "grpc"
	case "http", "h2", "splithttp", "xhttp":
		return "xhttp"
	case "httpupgrade":
		return "httpupgrade"
	case "kcp", "mkcp":
		return "kcp"
	default:
		return n
	}
}

func resolveAddress(host string) string {
	h := strings.Trim(host, "[]")
	if ip := net.ParseIP(h); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
		return ip.String()
	}
	if addrs, lerr := lookupIPv4(h); lerr == nil && len(addrs) > 0 {
		return addrs[0]
	}
	return h
}

func normalizeServerPort(raw string, def int) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return def, nil
	}
	port, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || port <= 0 || port > 65535 {
		return 0, errors.New("некорректный порт")
	}
	return port, nil
}

func parseStreamQuery(q url.Values, s *Server) {
	net := normalizeNetwork(q.Get("type"))
	if net == "" {
		net = "tcp"
	}
	s.Type = net
	if q.Get("type") == "" {
		s.Type = "tcp"
	}
	s.SNI = q.Get("sni")
	s.Fingerprint = q.Get("fp")
	s.PublicKey = q.Get("pbk")
	s.ShortID = q.Get("sid")
	s.SpiderX = q.Get("spx")
	s.Path = q.Get("path")
	s.Host = q.Get("host")
	s.ServiceName = q.Get("serviceName")
	s.Mode = q.Get("mode")
	s.ALPN = splitComma(q.Get("alpn"))
	if net == "grpc" && s.ServiceName == "" && s.Path != "" {
		s.ServiceName = s.Path
	}
	if net == "xhttp" {
		s.XHTTPMode = q.Get("mode")
		if s.XHTTPMode == "multi" {
			s.XHTTPMode = ""
		}
		if s.XHTTPMode == "" {
			s.XHTTPMode = "auto"
		}
		if raw := q.Get("extra"); raw != "" {
			if json.Valid([]byte(raw)) && strings.HasPrefix(strings.TrimSpace(raw), "{") {
				s.XHTTPExtra = json.RawMessage(raw)
			}
		}
	}
	if net == "ws" || net == "httpupgrade" {
		if s.Path == "" {
			s.Path = "/"
		}
	}
	if s.Type == "ws" && len(s.ALPN) == 0 {
		s.ALPN = []string{"http/1.1"}
	}
	if s.SNI == "" {
		s.SNI = s.Host
	}
}

func parseVLESS(line string) (*Server, error) {
	u, err := url.Parse(line)
	if err != nil {
		return nil, err
	}
	if u.User == nil || u.User.Username() == "" {
		return nil, errors.New("missing uuid")
	}
	host := u.Hostname()
	port, err := normalizeServerPort(u.Port(), 0)
	if err != nil || port == 0 || host == "" {
		return nil, errors.New("bad host/port")
	}
	q := u.Query()
	s := &Server{
		Protocol:   "vless",
		Hostname:   host,
		Port:       port,
		UUID:       u.User.Username(),
		Flow:       q.Get("flow"),
		Encryption: q.Get("encryption"),
		Security:   strings.ToLower(q.Get("security")),
		Name:       u.Fragment,
	}
	parseStreamQuery(q, s)
	if s.Encryption == "" {
		s.Encryption = "none"
	}
	if s.Security == "" {
		s.Security = "none"
	}
	if s.SNI == "" {
		s.SNI = host
	}
	if s.Name == "" {
		s.Name = fmt.Sprintf("%s:%d", host, port)
	}
	s.Address = resolveAddress(host)
	return s, nil
}

func parseTrojan(line string) (*Server, error) {
	u, err := url.Parse(line)
	if err != nil {
		return nil, err
	}
	if u.User == nil || u.User.Username() == "" {
		return nil, errors.New("missing password")
	}
	host := u.Hostname()
	port, err := normalizeServerPort(u.Port(), 443)
	if err != nil || host == "" {
		return nil, errors.New("bad host/port")
	}
	q := u.Query()
	s := &Server{
		Protocol: "trojan",
		Hostname: host,
		Port:     port,
		Password: u.User.Username(),
		Security: strings.ToLower(q.Get("security")),
		Name:     u.Fragment,
	}
	parseStreamQuery(q, s)
	if s.Security == "" {
		s.Security = "tls"
	}
	if s.SNI == "" {
		s.SNI = host
	}
	if s.Name == "" {
		s.Name = fmt.Sprintf("%s:%d", host, port)
	}
	s.Address = resolveAddress(host)
	return s, nil
}

type vmessLink struct {
	PS   string          `json:"ps"`
	Add  string          `json:"add"`
	Port json.RawMessage `json:"port"`
	ID   string          `json:"id"`
	Aid  json.RawMessage `json:"aid"`
	Scy  string          `json:"scy"`
	Net  string          `json:"net"`
	Type string          `json:"type"`
	Host string          `json:"host"`
	Path string          `json:"path"`
	TLS  string          `json:"tls"`
	SNI  string          `json:"sni"`
	Alpn string          `json:"alpn"`
	FP   string          `json:"fp"`
}

func jsonInt(raw json.RawMessage) int {
	v := strings.TrimSpace(string(raw))
	v = strings.Trim(v, `"`)
	if v == "" {
		return 0
	}
	n, _ := strconv.Atoi(v)
	return n
}

func parseVMess(line string) (*Server, error) {
	payload := strings.TrimSpace(line)
	if i := strings.Index(strings.ToLower(payload), "vmess://"); i >= 0 {
		payload = payload[i+len("vmess://"):]
	}
	if i := strings.Index(payload, "#"); i >= 0 {
		payload = payload[:i]
	}
	dec, err := decodeBase64Flexible(payload)
	if err != nil {
		return nil, errors.New("vmess: bad base64")
	}
	var v vmessLink
	if err := json.Unmarshal([]byte(dec), &v); err != nil {
		return nil, errors.New("vmess: bad json")
	}
	if v.Add == "" || v.ID == "" {
		return nil, errors.New("vmess: missing address or id")
	}
	host := strings.Trim(v.Add, "[]")
	port := jsonInt(v.Port)
	if port <= 0 || port > 65535 {
		return nil, errors.New("vmess: bad port")
	}
	net := normalizeNetwork(v.Net)
	security := strings.ToLower(strings.TrimSpace(v.TLS))
	if security == "" || security == "none" {
		security = "none"
	}
	s := &Server{
		Protocol:    "vmess",
		Hostname:    host,
		Port:        port,
		UUID:        v.ID,
		Encryption:  strings.TrimSpace(v.Scy),
		Security:    security,
		Type:        net,
		SNI:         v.SNI,
		Fingerprint: v.FP,
		ALPN:        splitComma(v.Alpn),
		Path:        v.Path,
		Host:        v.Host,
		Name:        strings.TrimSpace(v.PS),
	}
	if s.Encryption == "" {
		s.Encryption = "auto"
	}
	if s.Type == "grpc" {
		s.ServiceName = v.Path
	}
	if s.Type == "xhttp" {
		s.XHTTPMode = "auto"
	}
	if s.Type == "ws" || s.Type == "httpupgrade" {
		if s.Path == "" {
			s.Path = "/"
		}
		if len(s.ALPN) == 0 {
			s.ALPN = []string{"http/1.1"}
		}
	}
	if s.SNI == "" {
		s.SNI = s.Host
	}
	if s.SNI == "" {
		s.SNI = host
	}
	if s.Name == "" {
		s.Name = fmt.Sprintf("%s:%d", host, port)
	}
	s.Address = resolveAddress(host)
	return s, nil
}

func parseShadowsocks(line string) (*Server, error) {
	body := strings.TrimSpace(line)
	if i := strings.Index(strings.ToLower(body), "ss://"); i >= 0 {
		body = body[i+len("ss://"):]
	}
	name := ""
	if i := strings.Index(body, "#"); i >= 0 {
		if dec, err := url.PathUnescape(body[i+1:]); err == nil {
			name = dec
		} else {
			name = body[i+1:]
		}
		body = body[:i]
	}
	if i := strings.Index(body, "?"); i >= 0 {
		q := body[i+1:]
		body = body[:i]
		if strings.TrimSpace(q) != "" {
			return nil, errors.New("плагины Shadowsocks не поддерживаются")
		}
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, errors.New("ss: empty link")
	}
	if !strings.Contains(body, "@") {
		dec, err := decodeBase64Flexible(body)
		if err != nil {
			return nil, errors.New("ss: bad base64")
		}
		body = strings.TrimSpace(dec)
	}
	at := strings.LastIndex(body, "@")
	if at < 0 {
		return nil, errors.New("ss: missing @")
	}
	cred := body[:at]
	hostport := body[at+1:]
	if !strings.Contains(cred, ":") {
		dec, err := decodeBase64Flexible(cred)
		if err != nil {
			return nil, errors.New("ss: bad credentials")
		}
		cred = dec
	}
	sep := strings.Index(cred, ":")
	if sep <= 0 {
		return nil, errors.New("ss: missing method")
	}
	method := strings.TrimSpace(cred[:sep])
	pass := cred[sep+1:]
	if dec, err := url.PathUnescape(pass); err == nil {
		pass = dec
	}
	if method == "" || pass == "" {
		return nil, errors.New("ss: missing method or password")
	}
	hp := hostport
	if !strings.Contains(hp, "://") {
		hp = "http://" + hp
	}
	u, err := url.Parse(hp)
	if err != nil {
		return nil, errors.New("ss: bad host")
	}
	host := u.Hostname()
	port, err := normalizeServerPort(u.Port(), 0)
	if err != nil || port == 0 || host == "" {
		return nil, errors.New("ss: bad host/port")
	}
	if name == "" {
		name = fmt.Sprintf("%s:%d", host, port)
	}
	return &Server{
		Protocol:   "shadowsocks",
		Hostname:   host,
		Port:       port,
		Method:     method,
		Password:   pass,
		Encryption: "",
		Security:   "none",
		Type:       "tcp",
		Name:       name,
		Address:    resolveAddress(host),
	}, nil
}

func parseSocks(line string) (*Server, error) {
	u, err := url.Parse(line)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	port, err := normalizeServerPort(u.Port(), 0)
	if err != nil || port == 0 || host == "" {
		return nil, errors.New("socks: bad host/port")
	}
	s := &Server{
		Protocol: "socks",
		Hostname: host,
		Port:     port,
		Security: "none",
		Type:     "tcp",
		Name:     u.Fragment,
	}
	if u.User != nil {
		s.Username = u.User.Username()
		s.Password, _ = u.User.Password()
		if s.Password == "" && !strings.Contains(s.Username, ":") {
			if dec, derr := decodeBase64Flexible(s.Username); derr == nil && strings.Contains(dec, ":") {
				parts := strings.SplitN(dec, ":", 2)
				s.Username, s.Password = parts[0], parts[1]
			}
		}
	}
	if s.Name == "" {
		s.Name = fmt.Sprintf("%s:%d", host, port)
	}
	s.Address = resolveAddress(host)
	return s, nil
}

func parseHTTPProxy(line string) (*Server, error) {
	u, err := url.Parse(line)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	port, err := normalizeServerPort(u.Port(), 0)
	if err != nil || port == 0 || host == "" {
		return nil, errors.New("http proxy: bad host/port")
	}
	s := &Server{
		Protocol: "http",
		Hostname: host,
		Port:     port,
		Security: "none",
		Type:     "tcp",
		Name:     u.Fragment,
	}
	if strings.EqualFold(u.Scheme, "https") {
		s.Security = "tls"
		s.SNI = host
	}
	if u.User != nil {
		s.Username = u.User.Username()
		s.Password, _ = u.User.Password()
		if s.Password == "" && !strings.Contains(s.Username, ":") {
			if dec, derr := decodeBase64Flexible(s.Username); derr == nil && strings.Contains(dec, ":") {
				parts := strings.SplitN(dec, ":", 2)
				s.Username, s.Password = parts[0], parts[1]
			}
		}
	}
	if s.Name == "" {
		s.Name = fmt.Sprintf("%s:%d", host, port)
	}
	s.Address = resolveAddress(host)
	return s, nil
}

func lookupIPv4(host string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var r net.Resolver
	ips, err := r.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ip := range ips {
		if v4 := ip.IP.To4(); v4 != nil {
			out = append(out, v4.String())
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no IPv4")
	}
	return out, nil
}

func splitComma(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// discoverCerts learns the leaf CN/SAN for each TLS server. Xray 26.x verifies
// by name (verifyPeerCertByName); many providers put a bare IP in SNI while
// the certificate carries a DNS name, so the name must be read from the cert.
func discoverCerts(servers []Server) {
	var wg sync.WaitGroup
	for i := range servers {
		if servers[i].Security != "tls" || net.ParseIP(servers[i].Address) == nil {
			continue
		}
		wg.Add(1)
		go func(s *Server) {
			defer wg.Done()
			d := &net.Dialer{Timeout: 6 * time.Second}
			cfg := &tls.Config{
				InsecureSkipVerify: true,
				ServerName:         s.SNI,
				NextProtos:         s.ALPN,
			}
			conn, err := tls.DialWithDialer(d, "tcp", net.JoinHostPort(s.Address, strconv.Itoa(s.Port)), cfg)
			if err != nil {
				return
			}
			defer conn.Close()
			certs := conn.ConnectionState().PeerCertificates
			if len(certs) == 0 {
				return
			}
			leaf := certs[0]
			if len(leaf.DNSNames) > 0 {
				s.CertName = leaf.DNSNames[0]
			} else if leaf.Subject.CommonName != "" && net.ParseIP(leaf.Subject.CommonName) == nil {
				s.CertName = leaf.Subject.CommonName
			}
		}(&servers[i])
	}
	wg.Wait()
}
