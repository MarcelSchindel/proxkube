package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
)

// security_hardening.go – looks on the nodes whether the strict profile really
// works. A setting in the configuration alone proves nothing.

// A Secret is read as etcd has stored it, and only its first characters.
// crictl is no option, newer kubeadm packages do not bring it along.
const hardenedCPScript = `P=/etc/kubernetes/pki/etcd; raw=
for i in $(sudo ctr -n k8s.io containers ls -q 'labels."io.kubernetes.container.name"==etcd,labels."io.kubernetes.pod.namespace"==kube-system' 2>/dev/null); do
  [ -n "$raw" ] || raw=$(sudo ctr -n k8s.io tasks exec --exec-id "proxkube-check-$$" "$i" etcdctl --endpoints=https://127.0.0.1:2379 --cacert=$P/ca.crt --cert=$P/server.crt --key=$P/server.key get /registry/secrets/ --prefix --limit=1 --print-value-only 2>/dev/null | head -c 18 | tr -cd 'a-z0-9:')
done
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
	line("Secrets are encrypted in etcd", true, func(m map[string]string) bool {
		return m["secrets"] == "" || strings.HasPrefix(m["secrets"], "k8s:enc:")
	})
	if sec.items[0].status == hOK && slices.ContainsFunc(facts, func(f hardenedFacts) bool { return f.cp && f.err == nil && f.kv["secrets"] == "" }) {
		// no answer proves neither the one nor the other
		sec.items[0] = hItem{label: "Encryption in etcd could not be checked", status: hWarn, bar: -1}
	}
	line("Audit log is written", true, func(m map[string]string) bool { return m["audit"] == "1" })
	line("Pod Security for every namespace", true, func(m map[string]string) bool { return m["admission"] == "1" })
	line("SSH only with a key, not as root", false, func(m map[string]string) bool { return m["password"] == "no" && m["root"] == "no" })
	line("Security updates by themselves", false, func(m map[string]string) bool { return m["updates"] == "enabled" })
	line("Kernel settings", false, func(m map[string]string) bool { return m["panic"] == "10" })
	sec.items = append(sec.items, silentVMs(facts)...)
	if len(sec.items) > 0 && !slices.ContainsFunc(facts, func(f hardenedFacts) bool { return f.err == nil }) { // nothing above is proven
		sec.items = sec.items[len(sec.items)-1:]
	}
	return sec, gaps
}

func silentVMs(facts []hardenedFacts) []hItem {
	silent := 0
	for _, f := range facts {
		if f.err != nil {
			silent++
		}
	}
	if silent == 0 {
		return nil
	}
	return []hItem{{label: "VMs that could not be checked", value: fmt.Sprint(silent), status: hWarn, bar: -1}}
}
