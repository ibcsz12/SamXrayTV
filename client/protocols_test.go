package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestParseNewProtocols(t *testing.T) {
	vmessPayload := b64(`{"v":"2","ps":"VMess WS","add":"203.0.113.5","port":"443","id":"33333333-3333-3333-3333-333333333333","aid":"0","scy":"auto","net":"ws","type":"none","host":"cdn.example.com","path":"/vm","tls":"tls","sni":"cdn.example.com","alpn":"h2,http/1.1","fp":"chrome"}`)
	ssFixed := "ss://" + b64("aes-256-gcm:pass word") + "@203.0.113.7:8388#SS%20Fixed"
	ssLegacy := "ss://" + b64("chacha20-ietf-poly1305:pw@203.0.113.8:8388") + "#SS%20Legacy"
	cases := []struct {
		name string
		link string
		want Server
	}{
		{
			name: "vmess",
			link: "vmess://" + vmessPayload,
			want: Server{Protocol: "vmess", Address: "203.0.113.5", Port: 443, UUID: "33333333-3333-3333-3333-333333333333", Encryption: "auto", Type: "ws", Security: "tls", Path: "/vm", Host: "cdn.example.com", SNI: "cdn.example.com", Name: "VMess WS"},
		},
		{
			name: "trojan",
			link: "trojan://secret@203.0.113.6:443?type=grpc&serviceName=svc&sni=example.org&security=tls#Tr",
			want: Server{Protocol: "trojan", Address: "203.0.113.6", Port: 443, Password: "secret", Type: "grpc", ServiceName: "svc", Security: "tls", SNI: "example.org", Name: "Tr"},
		},
		{
			name: "ss fixed",
			link: ssFixed,
			want: Server{Protocol: "shadowsocks", Address: "203.0.113.7", Port: 8388, Method: "aes-256-gcm", Password: "pass word", Security: "none", Type: "tcp", Name: "SS Fixed"},
		},
		{
			name: "ss legacy",
			link: ssLegacy,
			want: Server{Protocol: "shadowsocks", Address: "203.0.113.8", Port: 8388, Method: "chacha20-ietf-poly1305", Password: "pw", Security: "none", Type: "tcp", Name: "SS Legacy"},
		},
		{
			name: "socks5",
			link: "socks5://user:pass@192.168.0.152:10808#Test%20SOCKS5",
			want: Server{Protocol: "socks", Address: "192.168.0.152", Port: 10808, Username: "user", Password: "pass", Security: "none", Type: "tcp", Name: "Test SOCKS5"},
		},
		{
			name: "socks5 base64 auth",
			link: "socks5://" + b64("bob:sec ret") + "@192.168.0.152:10808#B64",
			want: Server{Protocol: "socks", Address: "192.168.0.152", Port: 10808, Username: "bob", Password: "sec ret", Security: "none", Type: "tcp", Name: "B64"},
		},
		{
			name: "http proxy",
			link: "http://192.168.0.152:10809#Test%20HTTP",
			want: Server{Protocol: "http", Address: "192.168.0.152", Port: 10809, Security: "none", Type: "tcp", Name: "Test HTTP"},
		},
		{
			name: "https proxy auth",
			link: "https://u:p@203.0.113.9:8443#Secure",
			want: Server{Protocol: "http", Address: "203.0.113.9", Port: 8443, Username: "u", Password: "p", Security: "tls", SNI: "203.0.113.9", Type: "tcp", Name: "Secure"},
		},
	}
	for _, tc := range cases {
		s, err := parseProxyLink(tc.link)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if s.Protocol != tc.want.Protocol || s.Address != tc.want.Address || s.Port != tc.want.Port ||
			s.UUID != tc.want.UUID || s.Password != tc.want.Password || s.Username != tc.want.Username ||
			s.Method != tc.want.Method || s.Encryption != tc.want.Encryption || s.Type != tc.want.Type ||
			s.Security != tc.want.Security || s.Path != tc.want.Path || s.Host != tc.want.Host ||
			s.SNI != tc.want.SNI || s.ServiceName != tc.want.ServiceName || s.Name != tc.want.Name {
			t.Fatalf("%s: got %+v, want %+v", tc.name, *s, tc.want)
		}
	}
}

func TestXHTTPExtraAndBuild(t *testing.T) {
	links := []string{
		"vless://11111111-1111-1111-1111-111111111111@203.0.113.10:443?security=reality&pbk=abc&sid=01&type=xhttp&path=%2Fx&host=cdn.example.com&mode=packet-up&sni=example.com&fp=chrome&extra=%7B%22noGRPCHeader%22%3Atrue%7D#XHTTP",
		"vless://22222222-2222-2222-2222-222222222222@203.0.113.11:443?security=tls&type=h2&path=%2Fh&host=h2.example.com#H2",
		"vmess://" + b64(`{"ps":"VM","add":"203.0.113.12","port":80,"id":"33333333-3333-3333-3333-333333333333","scy":"aes-128-gcm","net":"tcp","tls":""}`),
		"trojan://secret@203.0.113.13:443?type=ws&path=%2Ftr&host=tr.example.com#TR",
		"ss://" + b64("aes-256-gcm:pw") + "@203.0.113.14:8388#SS",
		"socks5://192.168.0.152:10808#Test SOCKS5",
		"http://192.168.0.152:10809#Test HTTP",
	}
	var servers []Server
	for _, l := range links {
		s, err := parseProxyLink(l)
		if err != nil {
			t.Fatalf("parse %s: %v", l, err)
		}
		servers = append(servers, *s)
	}
	for i := range servers {
		servers[i].Tag = "srv-" + itoa(i)
	}
	meta := &SubMeta{URL: "https://example.invalid/sub", Servers: servers}

	if servers[0].XHTTPMode != "packet-up" || len(servers[0].XHTTPExtra) == 0 {
		t.Fatalf("xhttp fields missing: %+v", servers[0])
	}
	if servers[1].Type != "xhttp" {
		t.Fatalf("h2 should map to xhttp, got %s", servers[1].Type)
	}
	cfgBytes, err := buildXrayConfig(meta, -1, "/tmp")
	if err != nil {
		t.Fatalf("auto config: %v", err)
	}
	autoCfg := string(cfgBytes)
	if !strings.Contains(autoCfg, `"xhttpSettings"`) || strings.Contains(autoCfg, `"httpSettings"`) {
		t.Fatalf("xhttp stream not built correctly: %s", autoCfg)
	}
	if !strings.Contains(autoCfg, `"noGRPCHeader": true`) {
		t.Fatalf("xhttp extra lost: %s", autoCfg)
	}

	for i, wantProto := range []string{"vless", "vless", "vmess", "trojan", "shadowsocks", "socks", "http"} {
		raw, err := buildXrayConfig(meta, i, "/tmp")
		if err != nil {
			t.Fatalf("config selected %d: %v", i, err)
		}
		var cfg struct {
			Outbounds []struct {
				Tag      string         `json:"tag"`
				Protocol string         `json:"protocol"`
				Settings map[string]any `json:"settings"`
			} `json:"outbounds"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatalf("bad config json: %v", err)
		}
		ob := cfg.Outbounds[i]
		if ob.Protocol != wantProto {
			t.Fatalf("selected %d: protocol %s, want %s", i, ob.Protocol, wantProto)
		}
		switch wantProto {
		case "shadowsocks":
			if ob.Settings["method"] != "aes-256-gcm" || ob.Settings["password"] != "pw" {
				t.Fatalf("ss settings: %+v", ob.Settings)
			}
		case "socks", "http":
			if _, legacy := ob.Settings["servers"]; legacy {
				t.Fatalf("%s settings must be flat: %+v", wantProto, ob.Settings)
			}
			if ob.Settings["address"] != "192.168.0.152" {
				t.Fatalf("%s address: %+v", wantProto, ob.Settings)
			}
		case "vmess":
			if ob.Settings["security"] != "aes-128-gcm" || ob.Settings["id"] == "" {
				t.Fatalf("vmess settings: %+v", ob.Settings)
			}
		case "trojan":
			if ob.Settings["password"] != "secret" {
				t.Fatalf("trojan settings: %+v", ob.Settings)
			}
		}
	}
}

func TestParseManualLinks(t *testing.T) {
	meta, err := parseManualLinks("socks5://192.168.0.152:10808#Test SOCKS5\n\nhttp://192.168.0.152:10809#Test HTTP\n", "")
	if err != nil {
		t.Fatalf("manual: %v", err)
	}
	if len(meta.Servers) != 2 || meta.Title != "Test SOCKS5" || meta.Servers[0].Tag != "srv-0" || meta.Servers[1].Tag != "srv-1" {
		t.Fatalf("manual meta: %+v", meta)
	}
	if _, err := parseManualLinks("garbage", ""); err == nil {
		t.Fatalf("garbage line must fail")
	}
	if _, err := parseManualLinks("", ""); err == nil {
		t.Fatalf("empty links must fail")
	}
}

func TestManualSubscriptionLifecycle(t *testing.T) {
	a := newTestApp(t)
	body := `{"links":"socks5://192.168.0.152:10808#Test SOCKS5\nhttp://192.168.0.152:10809#Test HTTP","name":"LAN proxies"}`
	req := httptest.NewRequest(http.MethodPost, "/api/manual", strings.NewReader(body))
	rec := httptest.NewRecorder()
	a.handleManual(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual add status %d: %s", rec.Code, rec.Body.String())
	}
	var st statusResp
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.SubURL == "" || !strings.HasPrefix(st.SubURL, "manual://") || st.Title != "LAN proxies" || len(st.Servers) != 2 {
		t.Fatalf("manual status: %+v", st)
	}
	if st.Servers[0].Protocol != "socks" || st.Servers[1].Protocol != "http" {
		t.Fatalf("manual protocols: %+v", st.Servers)
	}
	manualFile := manualPath(a.dir, st.SubURL)
	if _, err := os.Stat(manualFile); err != nil {
		t.Fatalf("manual file missing: %v", err)
	}

	// Reload through /api/sub using manual:// URL.
	subBody, _ := json.Marshal(map[string]string{"url": st.SubURL})
	req = httptest.NewRequest(http.MethodPost, "/api/sub", bytes.NewReader(subBody))
	rec = httptest.NewRecorder()
	a.handleSub(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual reload status %d: %s", rec.Code, rec.Body.String())
	}
	var st2 statusResp
	if err := json.Unmarshal(rec.Body.Bytes(), &st2); err != nil {
		t.Fatal(err)
	}
	if len(st2.Servers) != 2 || st2.SubURL != st.SubURL {
		t.Fatalf("manual reload state: %+v", st2)
	}

	// Deleting the active manual subscription removes the backing file.
	rec = deleteSubHTTP(t, a, st.SubURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual delete status %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(manualFile); !os.IsNotExist(err) {
		t.Fatalf("manual file should be removed, err=%v", err)
	}
}
