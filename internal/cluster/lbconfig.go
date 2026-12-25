package cluster

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// webFrontends forwards HTTP and HTTPS to Traefik on the workers. Only on
// Hetzner: there every server sends its public traffic to the load balancers.
func webFrontends(cfg core.Config) string {
	if !cfg.LBPair() || !strings.EqualFold(strings.TrimSpace(cfg.EnvString("DEPLOY_TARGET")), "hetzner") {
		return ""
	}
	start, count, name := cfg.WorkerIPStart, cfg.WorkerCount, VMNameWorker
	if count == 0 {
		start, count, name = cfg.CPIPStart, cfg.CPCount, VMNameCP
	}
	var b strings.Builder
	for _, f := range []struct {
		name           string
		port, nodePort int
	}{{"http", 80, 30080}, {"https", 443, 30443}} {
		fmt.Fprintf(&b, "frontend web-%[1]s\n    bind *:%[2]d\n    default_backend web-%[1]s-backend\nbackend web-%[1]s-backend\n    balance roundrobin\n    option tcp-check\n", f.name, f.port)
		for i := 0; i < count; i++ {
			fmt.Fprintf(&b, "    server %s %s:%d check fall 3 rise 2\n", name(cfg.ClusterName, i+1), core.IncrementIPv4(start, i), f.nodePort)
		}
	}
	return b.String()
}

// HAProxyConfig generates the haproxy.cfg content for the cluster LB VM(s).
// Each CP node gets a backend server entry on port 6443 – the Proxmox VMs and
// the external control planes (CP_EXTERNAL_IPS, e.g. a Raspberry Pi).
func HAProxyConfig(cfg core.Config) string {
	var backends strings.Builder
	for i := 0; i < cfg.CPCount; i++ {
		ip := core.IncrementIPv4(cfg.CPIPStart, i)
		name := VMNameCP(cfg.ClusterName, i+1)
		backends.WriteString(fmt.Sprintf("    server %s %s:6443 check fall 3 rise 2\n", name, ip))
	}
	for i, ip := range cfg.ExternalCPIPs() {
		backends.WriteString(fmt.Sprintf("    server %s-ext-cp-%d %s:6443 check fall 3 rise 2\n", cfg.ClusterName, i+1, ip))
	}
	return fmt.Sprintf(`global
    log /dev/log local0
    maxconn 2000
defaults
    log global
    mode tcp
    option tcplog
    timeout connect 10s
    timeout client 1m
    timeout server 1m
frontend k8s-api
    bind *:6443
    default_backend k8s-api-backend
backend k8s-api-backend
    balance roundrobin
    option tcp-check
%s`, backends.String()+webFrontends(cfg))
}

// VRRPRouterID derives the VRRP id from the cluster name, so two clusters (or
// a router using the common default 51) in the same LAN do not collide.
func VRRPRouterID(clusterName string) int {
	h := 0
	for _, c := range clusterName {
		h = (h*31 + int(c)) % 9973
	}
	return 20 + h%200
}

// KeepalivedConfig generates keepalived.conf for one LB VM. With a pair
// (peers set) the first LB is MASTER (priority 110), the second BACKUP (100);
// when HAProxy dies on the master its priority drops by 30 and the VIP moves.
// iface "" falls back to eth0.
func KeepalivedConfig(clusterName, vip string, primary bool, iface string, peers []string) string {
	state, prio := "MASTER", 110
	if !primary {
		state, prio = "BACKUP", 100
	}
	if strings.TrimSpace(iface) == "" {
		iface = "eth0"
	}
	unicast := ""
	if len(peers) > 0 {
		unicast = "    unicast_peer {\n"
		for _, p := range peers {
			unicast += "        " + p + "\n"
		}
		unicast += "    }\n"
	}
	pass := fmt.Sprintf("pk%06d", VRRPRouterID(clusterName)*4099%1000000)
	return fmt.Sprintf(`global_defs {
    enable_script_security
    script_user root
}
vrrp_script chk_haproxy {
    script "/usr/bin/pgrep -x haproxy"
    interval 2
    fall 2
    rise 2
    weight -30
}
vrrp_instance VI_1 {
    state %s
    interface %s
    virtual_router_id %d
    priority %d
    advert_int 1
    authentication {
        auth_type PASS
        auth_pass %s
    }
%s    virtual_ipaddress {
        %s
    }
    track_script {
        chk_haproxy
    }
}
`, state, iface, VRRPRouterID(clusterName), prio, pass, unicast, vip)
}
