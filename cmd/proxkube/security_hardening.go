package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
)

// security_hardening.go – looks on the nodes whether the strict profile really
// works. A setting in the configuration alone proves nothing.

// A Secret is read as etcd has stored it, and only its first characters.
const hardenedCPScript = `C="sudo crictl --runtime-endpoint unix:///run/containerd/containerd.sock"; P=/etc/kubernetes/pki/etcd
raw=$($C exec "$($C ps -q --name '^etcd$' | head -n 1)" etcdctl --endpoints https://127.0.0.1:2379 --cacert $P/ca.crt --cert $P/server.crt --key $P/server.key get /registry/secrets/ --prefix --limit 1 --print-value-only 2>/dev/null | head -c 18 | tr -cd 'a-z0-9:')
echo "secrets=$raw"
echo "audit=$(sudo find ` + "/var/log/kubernetes/audit" + ` -name audit.log -mmin -60 -size +0 2>/dev/null | wc -l)"
echo "admission=$(sudo grep -c -- --admission-control-config-file= /etc/kubernetes/manifests/kube-apiserver.yaml)"`

const hardenedNodeScript = `s=$(sudo sshd -T 2>/dev/null)
echo "password=$(echo "$s" | awk '$1=="passwordauthentication"{print $2}')"
echo "root=$(echo "$s" | awk '$1=="permitrootlogin"{print $2}')"
echo "updates=$(systemctl is-enabled unattended-upgrades 2>/dev/null)"
echo "panic=$(sysctl -n kernel.panic)"`

func parseKV(out string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m
}

// hardenedFacts is what one machine said.
type hardenedFacts struct {
	name string
	cp   bool
	kv   map[string]string
	err  error
}

func secHardeningSection(cfg runtimeConfig) (hSection, int) {
	if !installpkg.Hardened(cfg) {
		return hSection{title: "Strict profile", items: []hItem{{label: "Not used: Secrets in etcd are not encrypted, there is no audit log", status: hInfo, bar: -1}}}, 0
	}
	plans := installpkg.BuildVMPlan(cfg)
	facts := make([]hardenedFacts, len(plans))
	done := make(chan struct{}, len(plans))
	for i, p := range plans {
		go func() {
			defer func() { done <- struct{}{} }()
			f := hardenedFacts{name: p.Name, cp: p.Role == cluster.RoleCP}
			script := hardenedNodeScript
			if f.cp {
				script += "\n" + hardenedCPScript
			}
			var out string
			out, f.err = vmSSH(cfg, p.IP, "bash -c "+installpkg.ShellEscape(script))
			f.kv = parseKV(out)
			facts[i] = f
		}()
	}
	for range plans {
		<-done
	}
	return judgeHardening(facts)
}

// judgeHardening turns the answers into lines, one for each protection.
func judgeHardening(facts []hardenedFacts) (hSection, int) {
	sec, gaps := hSection{title: "Strict profile"}, 0
	line := func(label string, cpOnly bool, ok func(map[string]string) bool) {
		var bad []string
		for _, f := range facts {
			if f.err == nil && (f.cp || !cpOnly) && !ok(f.kv) {
				bad = append(bad, f.name)
			}
		}
		it := hItem{label: label, status: hOK, bar: -1}
		if len(bad) > 0 {
			it.status, it.value = hFail, "missing on "+strings.Join(bad, ", ")
			gaps++
		}
		sec.items = append(sec.items, it)
	}
	line("Secrets are encrypted in etcd", true, func(m map[string]string) bool { return strings.HasPrefix(m["secrets"], "k8s:enc:") })
	line("Audit log is written", true, func(m map[string]string) bool { return m["audit"] == "1" })
	line("Pod Security for every namespace", true, func(m map[string]string) bool { return m["admission"] == "1" })
	line("SSH only with a key, not as root", false, func(m map[string]string) bool { return m["password"] == "no" && m["root"] == "no" })
	line("Security updates by themselves", false, func(m map[string]string) bool { return m["updates"] == "enabled" })
	line("Kernel settings", false, func(m map[string]string) bool { return m["panic"] == "10" })
	silent := 0
	for _, f := range facts {
		if f.err != nil {
			silent++
		}
	}
	if silent > 0 {
		sec.items = append(sec.items, hItem{label: "VMs that could not be checked", value: fmt.Sprint(silent), status: hWarn, bar: -1})
		if silent == len(facts) { // nothing above is proven
			sec.items = sec.items[len(sec.items)-1:]
		}
	}
	return sec, gaps
}
