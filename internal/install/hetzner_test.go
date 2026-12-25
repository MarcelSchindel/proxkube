package install

import (
	"testing"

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
