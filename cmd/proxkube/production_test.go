package main

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/ha"
	"github.com/MarcelSchindel/proxkube/internal/hetzner"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
)

func servers(n int, freeGB int64) ha.Discovery {
	d := ha.Discovery{}
	for i := range n {
		d.Nodes = append(d.Nodes, ha.PVENode{Name: "pve" + string(rune('1'+i)), Online: true, MemTotal: (freeGB + 4) << 30, MemUsed: 2 << 30})
	}
	return d
}

func TestProductionPlan(t *testing.T) {
	cfg := runtimeConfig{ClusterName: "homelab", CPCount: 1, WorkerCount: 2, RawEnv: map[string]string{}}
	suggest := func(n int) string {
		if n != 9 {
			t.Errorf("asked for %d addresses", n)
		}
		return "192.168.1.200"
	}
	get := func(p productionPlan, k string) string {
		for _, v := range p.Values {
			if v[0] == k {
				return v[1]
			}
		}
		return ""
	}

	p := planProduction(cfg, servers(3, 32), suggest, "")
	if !p.HA || p.Installed || len(p.Problems) > 0 || p.Addresses != 9 {
		t.Fatalf("%+v", p)
	}
	for k, want := range map[string]string{"SECURITY_PROFILE": "hardened", "CNI_PLUGIN": "cilium", "CP_COUNT": "3", "WORKER_COUNT": "3", "WORKER_MEMORY": "8192", "LB_COUNT": "2", "LONGHORN_REPLICA_COUNT": "3",
		"LB_VIP": "192.168.1.200", "LB_IP": "192.168.1.201", "LB2_IP": "192.168.1.202", "CP_IP_START": "192.168.1.203", "WORKER_IP_START": "192.168.1.206", "ADDON_AUTHENTIK": ""} {
		if got := get(p, k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	for _, k := range []string{"CP_PVE_NODES", "WORKER_PVE_NODES"} {
		hosts := strings.Split(get(p, k), ",")
		slices.Sort(hosts)
		if len(slices.Compact(hosts)) != 3 {
			t.Errorf("%s is not on three servers: %s", k, get(p, k))
		}
	}

	if p := planProduction(cfg, servers(3, 9), suggest, ""); get(p, "WORKER_MEMORY") == "8192" || len(p.Problems) > 0 {
		t.Errorf("smaller workers fit: %+v", p)
	}
	if p := planProduction(cfg, servers(3, 4), suggest, ""); len(p.Problems) == 0 || p.HA {
		t.Errorf("it does not fit: %+v", p)
	}
	for n, text := range map[int]string{1: "One server", 2: "Two servers"} {
		p := planProduction(cfg, servers(n, 32), suggest, "")
		if p.HA || p.Addresses != 0 || get(p, "CP_COUNT") != "" || !strings.Contains(strings.Join(p.Missing, "\n"), text) {
			t.Errorf("%d servers: %+v", n, p)
		}
	}
	planned := cfg
	planned.CPCount, planned.WorkerCount, planned.LBEnabled = 3, 3, true
	p = planProduction(planned, servers(3, 32), suggest, "")
	if !p.HA || p.Addresses != 0 || get(p, "CP_IP_START") != "" || get(p, "ADDON_LONGHORN") != "true" || get(p, "LONGHORN_REPLICA_COUNT") != "3" || get(p, "ADDON_LOCAL_PATH") != "false" {
		t.Errorf("rented servers keep their addresses and get copies of the data: %+v", p)
	}

	online := cfg
	online.RawEnv = map[string]string{"CLOUDFLARE_API_TOKEN": "x", "CLOUDFLARE_ZONE": "example.net", "CLOUDFLARE_DOMAIN": "k8s-test.example.net"}
	p = planProduction(online, servers(3, 32), suggest, "")
	for _, k := range []string{"ADDON_CERT_MANAGER", "ADDON_EXTERNAL_DNS", "ADDON_AUTHENTIK"} {
		if get(p, k) != "true" {
			t.Errorf("with a domain %s is needed", k)
		}
	}

	d := servers(3, 32)
	d.Guests = []ha.Guest{{Name: "homelab-cp-1"}}
	if !planProduction(cfg, d, suggest, "").Installed {
		t.Error("the cluster is there already")
	}
}

func TestProductionIsWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.env")
	if err := os.WriteFile(path, []byte("CLUSTER_NAME=homelab\nPROXMOX_HOST=192.168.1.2\nPROXMOX_NODE=pve1\nPROXMOX_API_TOKEN_ID=a@pam!b\nPROXMOX_API_TOKEN_SECRET=c\nCP_COUNT=1\nADDON_LOCAL_PATH=\"true\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := runtimeConfig{ClusterName: "homelab", CPCount: 1, RawEnv: map[string]string{}}
	p := planProduction(cfg, servers(3, 32), nil, "")
	if err := writeProduction(cfg, path, p); err == nil {
		t.Error("written without addresses")
	}
	p = planProduction(cfg, servers(3, 32), nil, "192.168.1.200")
	if err := writeProduction(cfg, path, p); err != nil {
		t.Fatal(err)
	}
	c, err := core.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !installpkg.Hardened(c) || c.CPCount != 3 || !c.LBEnabled {
		t.Errorf("%+v", c)
	}
	if _, err := installpkg.HardenFiles(c); err != nil {
		t.Error(err)
	}
	seen := map[string]string{}
	for _, v := range installpkg.BuildVMPlan(c) {
		if other := seen[v.IP]; other != "" {
			t.Errorf("%s and %s have the same address", v.Name, other)
		}
		seen[v.IP] = v.Name
	}
	if want := []string{"longhorn", "metrics-server", "traefik", "kyverno", "monitoring", "falco"}; !slices.Equal(enabledAddons(c), want) {
		t.Errorf("order: %v", enabledAddons(c))
	}
	key := c.EnvString(installpkg.EncryptionKey)
	if err := writeProduction(c, path, p); err != nil {
		t.Fatal(err)
	}
	if c, err = core.Load(path); err != nil || c.EnvString(installpkg.EncryptionKey) != key {
		t.Error("a second time must keep the key", err)
	}
}

func TestWriteDomain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.env")
	if err := os.WriteFile(path, []byte("CLUSTER_NAME=a\nPROXMOX_HOST=192.168.1.2\nPROXMOX_NODE=pve\nPROXMOX_API_TOKEN_ID=a@pam!b\nPROXMOX_API_TOKEN_SECRET=c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	zones := []string{"example.net", "home.example.net"}
	for domain, zone := range map[string]string{"k8s.example.net": "example.net", "a.home.example.net": "home.example.net", "example.net": "example.net", "badexample.net": "", "example.org": ""} {
		c, err := writeDomain(path, domain, "secret", zones)
		if (err != nil) != (zone == "") || zone != "" && (c.EnvString("CLOUDFLARE_ZONE") != zone || c.EnvString("CLOUDFLARE_DOMAIN") != domain) {
			t.Errorf("%s: zone %q, %v", domain, c.EnvString("CLOUDFLARE_ZONE"), err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Error("the token is in the message")
		}
	}
}

// What is being installed is not a cluster yet: after a break the template can
// still be changed.
func TestUnfinishedIsNotInstalled(t *testing.T) {
	cfg := runtimeConfig{ClusterName: "homelab", CPCount: 1, RawEnv: map[string]string{}}
	d := servers(3, 32)
	d.Guests = []ha.Guest{{Name: "homelab-cp-1"}}
	path := filepath.Join(t.TempDir(), "c.env")
	if p := finishedOnly(planProduction(cfg, d, nil, ""), path); !p.Installed {
		t.Error("the cluster is there")
	}
	if err := installpkg.WriteState(installerStatePath(path), installpkg.State{Building: "mark"}); err != nil {
		t.Fatal(err)
	}
	if p := finishedOnly(planProduction(cfg, d, nil, ""), path); p.Installed {
		t.Error("it is only half done")
	}
}

func TestJudgeHardening(t *testing.T) {
	good := map[string]string{"secrets": "k8s:enc:secretbox:", "audit": "1", "admission": "1", "password": "no", "root": "no", "updates": "enabled", "panic": "10"}
	plain := map[string]string{"secrets": "k8sv1secret", "audit": "1", "admission": "1", "password": "yes", "root": "no", "updates": "enabled", "panic": "10"}
	known := engineTexts(t)
	check := func(facts []hardenedFacts, gaps int, worst hStatus) {
		t.Helper()
		sec, g := judgeHardening(facts)
		found := false
		for _, it := range sec.items {
			found = found || it.status == worst
			for _, s := range []string{it.label, it.value} {
				if len(s) > 2 && !slices.ContainsFunc(known, func(re *regexp.Regexp) bool { return re.MatchString(s) }) {
					t.Errorf("%q has no German text in en.json", s)
				}
			}
		}
		if g != gaps || !found {
			t.Errorf("%d gaps, want %d: %+v", g, gaps, sec.items)
		}
	}
	check([]hardenedFacts{{name: "cp-1", cp: true, kv: good}, {name: "worker-1", kv: good}}, 0, hOK)
	check([]hardenedFacts{{name: "cp-1", cp: true, kv: plain}, {name: "worker-1", kv: good}}, 2, hFail)
	check([]hardenedFacts{{name: "cp-1", cp: true, err: errors.New("timeout")}}, 0, hWarn)
	silent := maps.Clone(good)
	silent["secrets"] = ""
	check([]hardenedFacts{{name: "cp-1", cp: true, kv: silent}}, 0, hWarn)
	check([]hardenedFacts{{name: "cp-1", cp: true, kv: silent}, {name: "cp-2", cp: true, kv: plain}}, 2, hFail)
}

func TestMaintenanceDoesNotEndTheWait(t *testing.T) {
	down := &hetzner.APIError{Status: 503, Code: "MAINTENANCE"}
	n := 7
	if n = missed(n, down); n != 0 {
		t.Error("maintenance counts")
	}
	if missed(0, errors.New("timeout")) != 1 || missed(0, &hetzner.APIError{Status: 401}) <= 10 {
		t.Error("other errors must end it")
	}
	if !strings.Contains(down.Error(), "keep running") {
		t.Error(down)
	}
}
