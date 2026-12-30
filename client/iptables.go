package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	natChain    = "SAMXRAYTV"
	filterChain = "SAMXRAYTV_F"
)

func iptablesBin() string {
	for _, p := range []string{"/usr/sbin/iptables", "/sbin/iptables", "/usr/bin/iptables", "/bin/iptables"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("iptables"); err == nil {
		return p
	}
	return "iptables"
}

func ip6tablesBin() string {
	for _, p := range []string{"/usr/sbin/ip6tables", "/sbin/ip6tables", "/usr/bin/ip6tables", "/bin/ip6tables"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("ip6tables"); err == nil {
		return p
	}
	return ""
}

func runCmd(bin string, args ...string) (string, error) {
	cmd := exec.Command(bin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("%s %s: %v (%s)", bin, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func runIgnore(bin string, args ...string) {
	_ = exec.Command(bin, args...).Run()
}

func clearIPTables() {
	bin := iptablesBin()
	runIgnore(bin, "-t", "nat", "-D", "OUTPUT", "-j", natChain)
	runIgnore(bin, "-t", "nat", "-F", natChain)
	runIgnore(bin, "-t", "nat", "-X", natChain)
	runIgnore(bin, "-D", "OUTPUT", "-j", filterChain)
	runIgnore(bin, "-F", filterChain)
	runIgnore(bin, "-X", filterChain)
	if bin6 := ip6tablesBin(); bin6 != "" {
		runIgnore(bin6, "-t", "nat", "-D", "OUTPUT", "-j", natChain)
		runIgnore(bin6, "-t", "nat", "-F", natChain)
		runIgnore(bin6, "-t", "nat", "-X", natChain)
		runIgnore(bin6, "-D", "OUTPUT", "-j", filterChain)
		runIgnore(bin6, "-F", filterChain)
		runIgnore(bin6, "-X", filterChain)
	}
}

func applyIPTables(serverIPs []string, bypassIPs []string) error {
	clearIPTables()
	bin := iptablesBin()
	if _, err := runCmd(bin, "-t", "nat", "-N", natChain); err != nil {
		return err
	}
	natRules := [][]string{
		{"-d", "127.0.0.0/8", "-j", "RETURN"},
		{"-d", "10.0.0.0/8", "-j", "RETURN"},
		{"-d", "172.16.0.0/12", "-j", "RETURN"},
		{"-d", "192.168.0.0/16", "-j", "RETURN"},
		{"-d", "169.254.0.0/16", "-j", "RETURN"},
		{"-d", "224.0.0.0/4", "-j", "RETURN"},
		{"-d", "255.255.255.255/32", "-j", "RETURN"},
	}
	// Split-tunnel destinations leave before the REDIRECT rules. The TV kernel
	// lacks xt_owner/xt_mark, so domains are pre-resolved into these CIDRs.
	for _, cidr := range bypassIPs {
		natRules = append(natRules, []string{"-d", cidr, "-j", "RETURN"})
	}
	for _, ip := range serverIPs {
		natRules = append(natRules, []string{"-d", ip + "/32", "-j", "RETURN"})
	}
	// The dns-in inbound resolves through direct freedom outbound to dnsServerIP;
	// leaving 1.1.1.1 inside the UDP 53 redirect would loop DNS back into xray.
	natRules = append(natRules, []string{"-d", dnsServerIP + "/32", "-j", "RETURN"})
	natRules = append(natRules,
		[]string{"-p", "udp", "--dport", "53", "-j", "REDIRECT", "--to-ports", strconv.Itoa(dnsInboundPort)},
		[]string{"-p", "tcp", "-j", "REDIRECT", "--to-ports", strconv.Itoa(redirectPort)},
	)
	for _, r := range natRules {
		args := append([]string{"-t", "nat", "-A", natChain}, r...)
		if _, err := runCmd(bin, args...); err != nil {
			clearIPTables()
			return err
		}
	}
	if _, err := runCmd(bin, "-t", "nat", "-A", "OUTPUT", "-j", natChain); err != nil {
		clearIPTables()
		return err
	}

	if _, err := runCmd(bin, "-N", filterChain); err != nil {
		clearIPTables()
		return err
	}
	filterRules := [][]string{
		{"-o", "lo", "-j", "RETURN"},
		{"-d", "192.168.0.0/16", "-j", "RETURN"},
		{"-p", "udp", "--dport", "443", "-j", "REJECT"},
	}
	for _, r := range filterRules {
		args := append([]string{"-A", filterChain}, r...)
		if _, err := runCmd(bin, args...); err != nil {
			clearIPTables()
			return err
		}
	}
	if _, err := runCmd(bin, "-A", "OUTPUT", "-j", filterChain); err != nil {
		clearIPTables()
		return err
	}

	// If IPv6 is enabled on the TV, make sure apps cannot bypass the tunnel over v6.
	if bin6 := ip6tablesBin(); bin6 != "" {
		if _, err := runCmd(bin6, "-N", filterChain); err == nil {
			_ = exec.Command(bin6, "-A", filterChain, "-o", "lo", "-j", "RETURN").Run()
			_ = exec.Command(bin6, "-A", filterChain, "-j", "REJECT").Run()
			_ = exec.Command(bin6, "-A", "OUTPUT", "-j", filterChain).Run()
		}
	}
	return nil
}
