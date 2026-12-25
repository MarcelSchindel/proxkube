package install

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestKubeconfigAddresses(t *testing.T) {
	raw := []byte("clusters:\n- cluster:\n    server: https://10.10.10.200:6443\n")
	cfg := core.Config{CPIPStart: "10.10.10.200", RawEnv: map[string]string{"DEPLOY_TARGET": "hetzner", "HETZNER_PUBLIC_IP": "192.0.2.7"}}
	pub := kubeconfigServer(raw, "192.0.2.7")
	if string(pub) != "clusters:\n- cluster:\n    server: https://192.0.2.7:6443\n" {
		t.Errorf("public = %s", pub)
	}
	if string(kubeconfigForHost(cfg, pub)) != string(raw) {
		t.Errorf("host copy = %s", kubeconfigForHost(cfg, pub))
	}
}

func TestHetznerIngressIP(t *testing.T) {
	cfg := core.Config{RawEnv: map[string]string{"HETZNER_PRIVATE_NET": "10.1.1"}}
	if ip := HetznerIngressIP(cfg); ip != "10.1.1.200" {
		t.Errorf("single node: %s", ip)
	}
	cfg.WorkerCount = 1
	if ip := HetznerIngressIP(cfg); ip != "10.1.1.210" {
		t.Errorf("with workers: %s", ip)
	}
}

// Over several servers nothing may hang on a single worker or server.
func TestHetznerForwardsOverSeveralServers(t *testing.T) {
	cfg := core.Config{CPCount: 3, WorkerCount: 3, CPIPStart: "10.10.10.200", WorkerIPStart: "10.10.10.210", LBEnabled: true, LBCount: 2, LBIP: "10.10.10.197", LBVIP: "10.10.10.198",
		ProxmoxHost: "192.0.2.1", ProxmoxAPIURL: "https://192.0.2.1:8006",
		RawEnv: map[string]string{"DEPLOY_TARGET": "hetzner", "HETZNER_PUBLIC_IP": "192.0.2.1", "HETZNER_HOSTS": "pve1=192.0.2.1, pve2=192.0.2.2,pve3=192.0.2.3"}}
	want := []HetznerForward{{80, "10.10.10.198", 80}, {443, "10.10.10.198", 443}, {6443, "10.10.10.198", 6443}}
	for i, f := range HetznerForwards(cfg) {
		if f != want[i] {
			t.Errorf("forward %d = %+v", i, f)
		}
	}
	if ips := cfg.PublicIPs(); len(ips) != 3 || ips[2] != "192.0.2.3" {
		t.Errorf("public addresses = %v", ips)
	}
	if o := cfg.OnHost(cfg.HetznerHosts()[1]); o.ProxmoxHost != "192.0.2.2" || o.ProxmoxNode != "pve2" || o.ProxmoxAPIURL != "https://192.0.2.2:8006" {
		t.Errorf("on host 2: %+v", o)
	}
	ha := cluster.HAProxyConfig(cfg)
	for _, s := range []string{"bind *:80\n", "bind *:443\n", "10.10.10.212:30443 check", "10.10.10.210:30080 check", "10.10.10.202:6443 check"} {
		if !strings.Contains(ha, s) {
			t.Errorf("haproxy.cfg lacks %q", s)
		}
	}
	delete(cfg.RawEnv, "DEPLOY_TARGET")
	if strings.Contains(cluster.HAProxyConfig(cfg), "web-http") {
		t.Error("clusters at home keep their load balancer as it was")
	}
}
