package main

// install_helpers_network.go — network and storage auto-detection used during
// install: TCP connectivity polling, Proxmox host network introspection,
// and Proxmox storage selection.

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// waitForTCP polls addr:port until it accepts a connection or the deadline passes.
func waitForTCP(ctx context.Context, host string, port int, timeout, interval time.Duration) error {
	deadline := time.Now().Add(timeout)
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	var lastErr error
	for {
		dialer := net.Dialer{Timeout: 4 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
	return fmt.Errorf("timeout after %s: %w", timeout, lastErr)
}

// detectProxmoxStorage returns the best available Proxmox storage pool for VM images.
func detectProxmoxStorage(cfg runtimeConfig) (string, error) {
	out, err := pveSSH(cfg, "pvesm status -content images 2>/dev/null | awk 'NR>1 && $1 != \"\" {print $1}'")
	if err != nil {
		return "", err
	}
	names := splitNonEmptyLines(out)
	if len(names) == 0 {
		out, err = pveSSH(cfg, "pvesm status 2>/dev/null | awk 'NR>1 && $1 != \"\" {print $1}'")
		if err != nil {
			return "", err
		}
		names = splitNonEmptyLines(out)
	}
	if len(names) == 0 {
		return "", fmt.Errorf("no storage found via pvesm status")
	}
	preferred := []string{"local-lvm", "local-zfs", "local"}
	for _, p := range preferred {
		for _, n := range names {
			if n == p {
				return n, nil
			}
		}
	}
	return names[0], nil
}

// detectHostNetwork reads the Proxmox host's primary network interface to derive
// the subnet base, prefix length, and default gateway for VM auto-configuration.
func detectHostNetwork(cfg runtimeConfig) (base, prefix, gw string, err error) {
	cidrOut, err := pveSSH(cfg, "ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i==\"src\"){print $(i+1); exit}}'")
	if err != nil {
		return "", "", "", err
	}
	srcIP := strings.TrimSpace(cidrOut)
	if srcIP == "" {
		srcIP = strings.TrimSpace(cfg.ProxmoxHost)
	}
	if srcIP == "" {
		return "", "", "", fmt.Errorf("could not detect host source ip")
	}
	cidrOut, err = pveSSH(cfg, fmt.Sprintf("ip -4 -o addr show | awk '{print $4}' | grep -m1 '^%s/'", srcIP))
	if err != nil {
		return "", "", "", err
	}
	cidr := strings.TrimSpace(cidrOut)
	if cidr == "" {
		return "", "", "", fmt.Errorf("could not resolve host cidr for ip %s", srcIP)
	}
	parts := strings.Split(cidr, "/")
	if len(parts) != 2 {
		return "", "", "", fmt.Errorf("invalid cidr: %s", cidr)
	}
	ip := parts[0]
	prefix = parts[1]
	oct := strings.Split(ip, ".")
	if len(oct) != 4 {
		return "", "", "", fmt.Errorf("invalid ipv4: %s", ip)
	}
	base = strings.Join(oct[:3], ".")
	gwOut, err := pveSSH(cfg, "ip route show default 2>/dev/null | awk '/^default/{print $3;exit}'")
	if err != nil {
		return "", "", "", err
	}
	gw = strings.TrimSpace(gwOut)
	if gw == "" {
		gw = base + ".1"
	}
	return base, prefix, gw, nil
}

// detectHostDNS returns the first IPv4 nameserver of the Proxmox host that VMs can use
// (loopback resolvers such as systemd-resolved's 127.0.0.53 are skipped).
func detectHostDNS(cfg runtimeConfig) string {
	out, err := pveSSH(cfg, "awk '/^nameserver/{print $2}' /etc/resolv.conf 2>/dev/null")
	if err != nil {
		return ""
	}
	for _, f := range strings.Fields(out) {
		ip := net.ParseIP(f)
		if ip != nil && ip.To4() != nil && !ip.IsLoopback() {
			return f
		}
	}
	return ""
}
