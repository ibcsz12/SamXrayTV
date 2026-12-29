package main

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestParseAndBuildConfig(t *testing.T) {
	links := []string{
		"vless://11111111-1111-1111-1111-111111111111@203.0.113.10:443?security=reality&pbk=abc&sid=01&type=tcp&flow=xtls-rprx-vision&sni=example.com&fp=chrome#Reality%20node",
		"vless://22222222-2222-2222-2222-222222222222@203.0.113.11:80?security=none&type=ws&path=%2Fws&host=cdn.example.com#WS%20node",
	}
	var servers []Server
	for _, line := range links {
		s, err := parseVLESS(line)
		if err != nil {
			t.Fatalf("parse %q: %v", line, err)
		}
		servers = append(servers, *s)
	}
	if len(servers) != 2 {
		t.Fatalf("want 2 servers, got %d", len(servers))
	}
	meta := &SubMeta{URL: "https://example.invalid/sub", Servers: servers}
	for i := range meta.Servers {
		meta.Servers[i].Tag = "srv-" + itoa(i)
	}

	autoCfg, err := buildXrayConfig(meta, -1, "/tmp")
	if err != nil {
		t.Fatalf("config auto: %v", err)
	}
	var generic map[string]any
	if err := json.Unmarshal(autoCfg, &generic); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if _, ok := generic["observatory"]; !ok {
		t.Fatalf("auto config missing observatory")
	}
	if !strings.Contains(string(autoCfg), "balancerTag") {
		t.Fatalf("auto config missing balancer")
	}

	manualCfg, err := buildXrayConfig(meta, 1, "/tmp")
	if err != nil {
		t.Fatalf("config manual: %v", err)
	}
	if strings.Contains(string(manualCfg), "balancerTag") {
		t.Fatalf("manual config should not contain balancer")
	}
	if !strings.Contains(string(manualCfg), "wsSettings") {
		t.Fatalf("wsSettings missing")
	}
	if !strings.Contains(string(autoCfg), "realitySettings") {
		t.Fatalf("realitySettings missing")
	}
	if _, err := url.Parse(links[0]); err != nil {
		t.Fatal(err)
	}
}
