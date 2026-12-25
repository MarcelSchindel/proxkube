package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/hetzner"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
)

func groupConfig(t *testing.T) (*hetznerCLI, runtimeConfig) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	h := &hetznerCLI{cfgPath: filepath.Join(home, "ha.env"), env: map[string]string{}, args: []string{"setup", "--replicated-storage"}}
	pin := strings.Repeat("a", 64)
	hosts := []hetzner.Host{
		{IP: "192.0.2.1", Node: "pve1", TokenID: "root@pam!x", TokenSecret: "s", TLSPin: pin, RAMMiB: 64000, Cores: 8, PoolGB: 380},
		{IP: "192.0.2.2", Node: "pve2", TLSPin: pin, RAMMiB: 64000, Cores: 8, PoolGB: 380},
		{IP: "192.0.2.3", Node: "pve3", TLSPin: pin, RAMMiB: 64000, Cores: 8, PoolGB: 380},
	}
	captureStdout(t, func() {
		if err := h.writeGroupConfig("ha", []hetzner.Request{{Server: 1}, {Server: 2}, {Server: 3}}, hosts, "/k"); err != nil {
			t.Fatal(err)
		}
	})
	cfg, err := loadRuntimeConfig(h.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	return h, cfg
}

// Every role is spread so that any one server may fail.
func TestGroupConfigSpreadsTheVMs(t *testing.T) {
	_, cfg := groupConfig(t)
	on := map[string]map[string]int{}
	ids := map[int]bool{}
	for _, p := range installpkg.BuildVMPlan(cfg) {
		if ids[p.VMID] {
			t.Errorf("VMID %d is used twice", p.VMID)
		}
		ids[p.VMID] = true
		role := string(p.Role)
		if on[role] == nil {
			on[role] = map[string]int{}
		}
		on[role][p.Node]++
	}
	total := 0
	for role, nodes := range on {
		for node, n := range nodes {
			total += n
			if n != 1 {
				t.Errorf("%d × %s on %s", n, role, node)
			}
		}
	}
	if total != 8 || !cfg.LBPair() || len(cfg.HetznerHosts()) != 3 || cfg.EnvString("ADDON_LONGHORN") != "true" {
		t.Errorf("%d VMs: %v", total, on)
	}
}

func TestUseLivingHost(t *testing.T) {
	_, cfg := groupConfig(t)
	cfg.KubeconfigPath = filepath.Join(t.TempDir(), "kube")
	if err := os.WriteFile(cfg.KubeconfigPath, []byte("server: https://192.0.2.1:6443\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := useLivingHost(cfg, func(string) bool { return true }); c.ProxmoxHost != "192.0.2.1" {
		t.Errorf("switched without need to %s", c.ProxmoxHost)
	}
	c := useLivingHost(cfg, func(ip string) bool { return ip == "192.0.2.3" })
	kube, _ := os.ReadFile(cfg.KubeconfigPath)
	if c.ProxmoxHost != "192.0.2.3" || c.ProxmoxAPIURL != "https://192.0.2.3:8006" || c.ProxmoxNode != "pve1" || string(kube) != "server: https://192.0.2.3:6443\n" {
		t.Errorf("host %s, API %s, kubeconfig %s", c.ProxmoxHost, c.ProxmoxAPIURL, kube)
	}
	if c := useLivingHost(core.Config{ProxmoxHost: "10.0.0.1"}, func(string) bool { t.Error("a cluster at home was probed"); return false }); c.ProxmoxHost != "10.0.0.1" {
		t.Error("changed")
	}
}
