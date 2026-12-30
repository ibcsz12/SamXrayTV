package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
	"golang.org/x/net/proxy"
)

// miniHTTPProxy answers proxied plain-HTTP requests with 200 "ok" or tunnels CONNECT to checkPort.
func miniHTTPProxy(t *testing.T, checkPort string) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				if req.Method == http.MethodConnect {
					_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
					out, derr := net.DialTimeout("tcp", "127.0.0.1:"+checkPort, 2*time.Second)
					if derr != nil {
						return
					}
					defer out.Close()
					done := make(chan struct{}, 2)
					go func() { _, _ = io.Copy(out, br); done <- struct{}{} }()
					go func() { _, _ = io.Copy(c, out); done <- struct{}{} }()
					<-done
					return
				}
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			}(c)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close(); wg.Wait() }
}

// miniSOCKS5Proxy accepts SOCKS5 CONNECT and redirects every connection to
// target (the local check server), which is enough to prove the Xray socks
// outbound speaks the protocol correctly.
func miniSOCKS5Proxy(t *testing.T, target string) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, portStr, _ := net.SplitHostPort(target)
	port, _ := strconv.Atoi(portStr)
	var wg sync.WaitGroup
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				hdr := make([]byte, 2)
				if _, err := io.ReadFull(c, hdr); err != nil || hdr[0] != 5 {
					return
				}
				methods := make([]byte, int(hdr[1]))
				if _, err := io.ReadFull(c, methods); err != nil {
					return
				}
				_, _ = c.Write([]byte{5, 0})
				req := make([]byte, 4)
				if _, err := io.ReadFull(c, req); err != nil || req[0] != 5 || req[1] != 1 {
					return
				}
				var addrLen int
				switch req[3] {
				case 1:
					addrLen = 4
				case 3:
					l := make([]byte, 1)
					if _, err := io.ReadFull(c, l); err != nil {
						return
					}
					addrLen = int(l[0])
				case 4:
					addrLen = 16
				default:
					return
				}
				buf := make([]byte, addrLen+2)
				if _, err := io.ReadFull(c, buf); err != nil {
					return
				}
				out, err := net.DialTimeout("tcp", target, 2*time.Second)
				if err != nil {
					_, _ = c.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer out.Close()
				ip := net.ParseIP(host).To4()
				if ip == nil {
					ip = net.IPv4(127, 0, 0, 1).To4()
				}
				reply := []byte{5, 0, 0, 1, ip[0], ip[1], ip[2], ip[3], 0, 0}
				binary.BigEndian.PutUint16(reply[8:], uint16(port))
				_, _ = c.Write(reply)
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(out, c); done <- struct{}{} }()
				go func() { _, _ = io.Copy(c, out); done <- struct{}{} }()
				<-done
			}(c)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close(); wg.Wait() }
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestLiveProxyOutbounds(t *testing.T) {
	// Local check server: any GET answers 200 "ok".
	checkLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	checkSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})}
	go func() { _ = checkSrv.Serve(checkLn) }()
	defer checkSrv.Close()

	socksAddr, stopSocks := miniSOCKS5Proxy(t, checkLn.Addr().String())
	defer stopSocks()
	httpAddr, stopHTTP := miniHTTPProxy(t, fmt.Sprint(checkLn.Addr().(*net.TCPAddr).Port))
	defer stopHTTP()

	xrayRedirectPort = freePort(t)
	xrayDNSInboundPort = freePort(t)
	xraySocksPort = freePort(t)
	xrayHTTPProxyPort = freePort(t)
	socksListen := fmt.Sprintf("127.0.0.1:%d", xraySocksPort)
	var prevSocks, prevHTTP int
	prevSocks, prevHTTP = xraySocksPort, xrayHTTPProxyPort
	_ = prevSocks
	_ = prevHTTP
	t.Cleanup(func() {
		xrayRedirectPort = redirectPort
		xrayDNSInboundPort = dnsInboundPort
		xraySocksPort = socksPort
		xrayHTTPProxyPort = httpProxyPort
	})
	links := fmt.Sprintf("socks5://%s#Local SOCKS5\nhttp://%s#Local HTTP\n", socksAddr, httpAddr)
	meta, err := parseManualLinks(links, "")
	if err != nil {
		t.Fatalf("parse manual: %v", err)
	}
	for idx := 0; idx < 2; idx++ {
		cfgBytes, err := buildXrayConfig(meta, idx, t.TempDir())
		if err != nil {
			t.Fatalf("config %d: %v", idx, err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
			t.Fatal(err)
		}
		// Local test has no geoip.dat/geosite.dat assets; drop geo rules only.
		routing := cfg["routing"].(map[string]any)
		rules := routing["rules"].([]any)
		kept := make([]any, 0, len(rules))
		for _, r := range rules {
			rm := r.(map[string]any)
			if _, ok := rm["domain"]; ok {
				continue
			}
			if ipv, ok := rm["ip"]; ok && strings.Contains(fmt.Sprint(ipv), "geoip:") {
				continue
			}
			kept = append(kept, r)
		}
		routing["rules"] = kept
		raw, _ := json.Marshal(cfg)

		inst, err := core.StartInstance("json", raw)
		if err != nil {
			t.Fatalf("start xray for %s: %v", meta.Servers[idx].Protocol, err)
		}
		dialer, err := proxy.SOCKS5("tcp", socksListen, nil, &net.Dialer{Timeout: 5 * time.Second})
		if err != nil {
			_ = inst.Close()
			t.Fatal(err)
		}
		client := &http.Client{
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
					return dialer.Dial(network, addr)
				},
			},
			Timeout: 8 * time.Second,
		}
		resp, err := client.Get("http://check.invalid/")
		if err != nil {
			_ = inst.Close()
			t.Fatalf("%s outbound via local socks failed: %v", meta.Servers[idx].Protocol, err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
		resp.Body.Close()
		_ = inst.Close()
		if resp.StatusCode != http.StatusOK || string(body) != "ok" {
			t.Fatalf("%s outbound: status %d body %q", meta.Servers[idx].Protocol, resp.StatusCode, string(body))
		}
		t.Logf("%s outbound ok: %d %q", meta.Servers[idx].Protocol, resp.StatusCode, string(body))
		time.Sleep(150 * time.Millisecond)
	}
}
