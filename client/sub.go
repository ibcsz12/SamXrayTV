package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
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
	Tag         string   `json:"tag"`
	Name        string   `json:"name"`
	Protocol    string   `json:"protocol"`
	Hostname    string   `json:"hostname"`
	Address     string   `json:"address"`
	Port        int      `json:"port"`
	UUID        string   `json:"uuid"`
	Flow        string   `json:"flow,omitempty"`
	Encryption  string   `json:"encryption"`
	Security    string   `json:"security"`
	Type        string   `json:"type"`
	SNI         string   `json:"sni,omitempty"`
	ALPN        []string `json:"alpn,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	PublicKey   string   `json:"publicKey,omitempty"`
	ShortID     string   `json:"shortId,omitempty"`
	SpiderX     string   `json:"spiderX,omitempty"`
	Path        string   `json:"path,omitempty"`
	Host        string   `json:"host,omitempty"`
	ServiceName string   `json:"serviceName,omitempty"`
	Mode        string   `json:"mode,omitempty"`
	CertName    string   `json:"certName,omitempty"`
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
	// User-Agent expected by Happ-compatible subscription panels; parity digit tracks MSK day.
	now := time.Now().UTC().Add(3 * time.Hour)
	parity := "6"
	if now.Day()%2 == 1 {
		parity = "5"
	}
	return "Happ/4.8.17/Linux/2612041646" + parity + "96"
}

func deviceHWID() string {
	sum := sha256.Sum256([]byte("samxraytv-device-v1"))
	return hex.EncodeToString(sum[:8])
}

func fetchSubscription(subURL string) (*SubMeta, error) {
	req, err := http.NewRequest(http.MethodGet, subURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", subUA())
	req.Header.Set("Connection", "close")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("X-Device-Locale", "ru")
	req.Header.Set("X-HWID", deviceHWID())
	req.Header.Set("X-Device-OS", "Linux")
	req.Header.Set("X-Ver-OS", "Tizen 6.0")
	req.Header.Set("X-Device-model", "Samsung Smart TV")
	req.Header.Set("X-Bundle-ID", "su.happ.desktop.linux")
	req.Header.Set("X-API-Version", "1.0")
	req.Header.Set("X-App-Version", "4.8.17")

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

	seen := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "vless://") {
			continue
		}
		s, perr := parseVLESS(line)
		if perr != nil || s == nil {
			continue
		}
		key := s.Address + ":" + strconv.Itoa(s.Port) + "|" + s.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		meta.Servers = append(meta.Servers, *s)
	}
	if len(meta.Servers) == 0 {
		return nil, errors.New("в ответе нет ни одного vless:// конфига")
	}
	for i := range meta.Servers {
		meta.Servers[i].Tag = fmt.Sprintf("srv-%d", i)
	}
	discoverCerts(meta.Servers)
	return meta, nil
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

func parseVLESS(line string) (*Server, error) {
	u, err := url.Parse(line)
	if err != nil {
		return nil, err
	}
	if u.User == nil || u.User.Username() == "" {
		return nil, errors.New("missing uuid")
	}
	host := u.Hostname()
	port, err := strconv.Atoi(u.Port())
	if err != nil || port <= 0 || port > 65535 || host == "" {
		return nil, errors.New("bad host/port")
	}
	q := u.Query()
	s := &Server{
		Protocol:    "vless",
		Hostname:    host,
		Port:        port,
		UUID:        u.User.Username(),
		Flow:        q.Get("flow"),
		Encryption:  q.Get("encryption"),
		Security:    strings.ToLower(q.Get("security")),
		Type:        strings.ToLower(q.Get("type")),
		SNI:         q.Get("sni"),
		Fingerprint: q.Get("fp"),
		PublicKey:   q.Get("pbk"),
		ShortID:     q.Get("sid"),
		SpiderX:     q.Get("spx"),
		Path:        q.Get("path"),
		Host:        q.Get("host"),
		ServiceName: q.Get("serviceName"),
		Mode:        q.Get("mode"),
		Name:        u.Fragment,
	}
	if s.Encryption == "" {
		s.Encryption = "none"
	}
	if s.Security == "" {
		s.Security = "none"
	}
	if s.Type == "" {
		s.Type = "tcp"
	}
	if s.ALPN = splitComma(q.Get("alpn")); len(s.ALPN) == 0 && s.Type == "ws" {
		s.ALPN = []string{"http/1.1"}
	}
	if s.SNI == "" {
		s.SNI = s.Host
	}
	if s.SNI == "" {
		s.SNI = host
	}
	if s.Type == "ws" && s.Path == "" {
		s.Path = "/"
	}
	if s.Name == "" {
		s.Name = fmt.Sprintf("%s:%d", host, port)
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
		s.Address = ip.To4().String()
	} else {
		if ip := net.ParseIP(host); ip != nil {
			s.Address = ip.String()
		} else if addrs, lerr := lookupIPv4(host); lerr == nil && len(addrs) > 0 {
			s.Address = addrs[0]
		} else {
			s.Address = host
		}
	}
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
