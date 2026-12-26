package cert

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

const kubeconfig = "clusters:\n- cluster:\n    certificate-authority-data: %s\n    server: https://%s:6443\nusers:\n- user:\n    client-certificate-data: %s\n    client-key-data: %s\n"

// rotate runs Rotate on three pretended control planes, of which one may stay
// broken after its restart. It returns what was done and the kubeconfigs after it.
func rotate(t *testing.T, broken string) (log []string, local, onHost string, err error) {
	t.Helper()
	oldVM, oldPVE := vm, pve
	t.Cleanup(func() { vm, pve = oldVM, oldPVE })
	file := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(file, []byte(fmt.Sprintf(kubeconfig, "CA", "vip", "old", "old")), 0o600); err != nil {
		t.Fatal(err)
	}
	last := ""
	vm = func(_ core.Config, ip, cmd string) (string, error) {
		switch {
		case strings.Contains(cmd, "certs renew"):
			last = "renew " + ip
		case strings.Contains(cmd, restartScriptPath):
			last = "restart " + ip
		case strings.HasPrefix(cmd, "bash -c"): // the readiness check
			if last == "restart "+broken {
				return "[-]etcd failed", fmt.Errorf("exit status 1")
			}
			last = "ready " + ip
		default:
			return fmt.Sprintf(kubeconfig, "CA", "10.0.0.1", "new", "newkey"), nil
		}
		log = append(log, last)
		return "", nil
	}
	pve = func(_ core.Config, cmd string) (string, error) {
		if !strings.HasPrefix(cmd, "cat ") {
			onHost += cmd
			return "", nil
		}
		ca := "ANOTHER"
		if strings.Contains(cmd, "config-k8s") {
			ca = "CA"
		}
		return fmt.Sprintf(kubeconfig, ca, "host", "old", "old"), nil
	}
	err = Rotate(core.Config{CPCount: 3, CPIPStart: "10.0.0.1", ClusterName: "k8s", KubeconfigPath: file}, func(string) {})
	data, _ := os.ReadFile(file)
	return log[3:], string(data), onHost, err // the first three are the check at the beginning
}

// Each control plane has to work again before the next one is touched, and it
// is asked itself, not the address of the cluster.
func TestRotateOneAfterTheOther(t *testing.T) {
	log, local, onHost, err := rotate(t, "nobody")
	if err != nil {
		t.Fatal(err)
	}
	want := "renew 10.0.0.1, restart 10.0.0.1, ready 10.0.0.1, renew 10.0.0.2, restart 10.0.0.2, ready 10.0.0.2, renew 10.0.0.3, restart 10.0.0.3, ready 10.0.0.3"
	if got := strings.Join(log, ", "); got != want {
		t.Errorf("order = %s", got)
	}
	if local != fmt.Sprintf(kubeconfig, "CA", "vip", "new", "newkey") {
		t.Errorf("kubeconfig = %s", local)
	}
	if !strings.Contains(onHost, "config-k8s") || strings.Contains(onHost, "/root/.kube/config'") {
		t.Errorf("on the host: %s", onHost)
	}
}

func TestRotateStopsAtABrokenControlPlane(t *testing.T) {
	log, _, _, err := rotate(t, "10.0.0.2")
	if err == nil || !strings.Contains(err.Error(), "etcd failed") || strings.Contains(strings.Join(log, " "), "10.0.0.3") {
		t.Errorf("went on: %v, %v", err, log)
	}
}

func TestScripts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scripts run on Linux nodes")
	}
	for name, c := range map[string]struct {
		state, curl string
		restart, up bool
	}{
		"all well":         {`[ -f "$PROXKUBE_ROOT/etc/kubernetes/manifests/etcd.yaml" ] && echo "etcd 1 RUNNING" || echo "etcd 1 STOPPED"`, "echo -n ok", true, true},
		"etcd never stops": {`echo "etcd 1 RUNNING"`, "echo '[-]etcd failed: reason withheld'", false, false},
		"no containerd":    {"exit 1", "echo -n ok", false, true},
	} {
		root, bin := t.TempDir(), t.TempDir()
		m := filepath.Join(root, "etc/kubernetes/manifests")
		if err := os.MkdirAll(m, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler", "other"} {
			_ = os.WriteFile(filepath.Join(m, f+".yaml"), nil, 0o600)
		}
		for f, s := range map[string]string{"ctr": `[ "$3" = tasks ] || { [[ "$*" != *'"==etcd,'* ]] || echo etcd; exit 0; }` + "\n" + c.state, "curl": c.curl, "sleep": "true"} {
			_ = os.WriteFile(filepath.Join(bin, f), []byte("#!/bin/bash\n"+s+"\n"), 0o755)
		}
		run := func(script string) (string, error) {
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "PROXKUBE_ROOT="+root, "PROXKUBE_WAIT=2")
			out, err := cmd.CombinedOutput()
			return string(out), err
		}
		if out, err := run(restartScript); (err == nil) != c.restart {
			t.Errorf("%s: restart = %v %s", name, err, out)
		}
		if left, _ := filepath.Glob(filepath.Join(m, "*.yaml")); len(left) != 5 {
			t.Errorf("%s: manifests = %v", name, left)
		}
		out, err := run("set -e\n" + ReadyScript)
		if (err == nil) != c.up || !c.up && !strings.Contains(out, "[-]etcd failed") {
			t.Errorf("%s: ready = %v %s", name, err, out)
		}
	}
}

// Right after the restart Longhorn still shows the old state: one good look is not enough.
func TestWaitVolumesHealthy(t *testing.T) {
	states := []string{"healthy", "degraded", "degraded", "healthy"}
	n := 0
	run := func(args ...string) (string, error) {
		if args[0] == "get" {
			return "crd", nil
		}
		s := states[min(n, len(states)-1)]
		n++
		return "pvc-1 attached " + s + " apps data\n", nil
	}
	if bad := waitVolumesHealthy(run, 5*time.Second, 20*time.Millisecond, 5*time.Millisecond, func(string) {}); bad != "" || n < 6 {
		t.Errorf("bad = %q after %d looks", bad, n)
	}
	states, n = []string{"degraded"}, 0
	if bad := waitVolumesHealthy(run, 20*time.Millisecond, time.Millisecond, 5*time.Millisecond, func(string) {}); bad != "apps/data" {
		t.Errorf("bad = %q", bad)
	}
}
