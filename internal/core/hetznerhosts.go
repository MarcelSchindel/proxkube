package core

import "strings"

// HostRef is one physical server of a cluster spread over several Hetzner servers.
type HostRef struct {
	Node string // Proxmox node name
	IP   string // public address
}

// HetznerHosts lists the servers of HETZNER_HOSTS ("pve1=192.0.2.1,pve2=…").
// Empty for a cluster on a single server.
func (c Config) HetznerHosts() []HostRef {
	if !strings.EqualFold(strings.TrimSpace(c.EnvString("DEPLOY_TARGET")), "hetzner") {
		return nil
	}
	var out []HostRef
	for _, e := range strings.Split(c.EnvString("HETZNER_HOSTS"), ",") {
		if node, ip, ok := strings.Cut(strings.TrimSpace(e), "="); ok && node != "" && ip != "" {
			out = append(out, HostRef{Node: strings.TrimSpace(node), IP: strings.TrimSpace(ip)})
		}
	}
	return out
}

// PublicIPs are the addresses under which a Hetzner cluster is reachable: every
// server accepts traffic for the whole cluster.
func (c Config) PublicIPs() []string {
	hosts := c.HetznerHosts()
	if ip := strings.TrimSpace(c.EnvString("HETZNER_PUBLIC_IP")); len(hosts) == 0 && ip != "" {
		return []string{ip}
	}
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, h.IP)
	}
	return out
}

// OnHost returns the config with another Proxmox host as the one to talk to.
func (c Config) OnHost(h HostRef) Config {
	if c.ProxmoxAPIURL == "https://"+c.ProxmoxHost+":8006" {
		c.ProxmoxAPIURL = "https://" + h.IP + ":8006"
	}
	c.ProxmoxHost, c.ProxmoxNode = h.IP, h.Node
	return c
}

// LBPair reports whether two load balancers share a virtual address.
func (c Config) LBPair() bool {
	return c.LBEnabled && c.LBCount >= 2 && c.CPCount+len(c.ExternalCPIPs()) > 1 && strings.TrimSpace(c.LBVIP) != ""
}
