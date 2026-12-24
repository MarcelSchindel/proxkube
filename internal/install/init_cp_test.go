package install

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// fakeVM scripts SSH answers for StepInitControlPlane: the first rule whose
// key occurs in the command wins.
type fakeVM struct {
	mu      sync.Mutex
	rules   [][2]string // {command substring, output}
	stream  []string    // lines kubeadm init prints
	written map[string]string
	lines   []string
}

func (f *fakeVM) answer(cmd string) string {
	for _, r := range f.rules {
		if strings.Contains(cmd, r[0]) {
			return r[1]
		}
	}
	return ""
}

func (f *fakeVM) deps() Deps {
	return Deps{
		VMSSSH: func(_ core.Config, _, cmd string) (string, error) { return f.answer(cmd), nil },
		VMSSHCtx: func(_ context.Context, _ core.Config, _, cmd string) (string, error) {
			return f.answer(cmd), nil
		},
		VMSSHStream: func(_ context.Context, _ core.Config, _, cmd string, onLine func(string)) error {
			if strings.Contains(cmd, "kubeadm init") {
				for _, l := range f.stream {
					onLine(l)
				}
			}
			return nil
		},
		PveSSH: func(core.Config, string) (string, error) { return "203.0.113.7\n", nil },
		WriteRemoteFile: func(_ core.Config, _, path, content, _ string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.written[path] = content
			return nil
		},
	}
}

func (f *fakeVM) reporter() Reporter {
	return nopReporter{LineReporter(func(l string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.lines = append(f.lines, l)
	})}
}

func initCfg() core.Config {
	return core.Config{
		ClusterName: "homelab", CPCount: 3, CPIPStart: "10.10.10.200", CPVMIDStart: 200,
		LBEnabled: true, LBCount: 2, LBIP: "10.10.10.191", LBVIP: "10.10.10.192",
		PodCIDR: "10.244.0.0/16", ServiceCIDR: "10.96.0.0/12", DNSDomain: "cluster.local", CPDNS: "10.10.10.1",
	}
}

func runInit(t *testing.T, f *fakeVM) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return StepInitControlPlane(f.deps())(ctx, initCfg(), nil, Options{}, f.reporter())
}

// Regression (HA lab): the VMs used the gateway as DNS server, which did not
// resolve – the step must say that clearly instead of a bare http=000.
func TestInitControlPlaneReportsBrokenDNS(t *testing.T) {
	f := &fakeVM{written: map[string]string{}, rules: [][2]string{
		{"kubeadm version", "v1.37.1"},
		{"ping_ok=0", "ping=1 dns=1 sysdns=0 http=000"},
	}}
	err := runInit(t, f)
	if err == nil || !strings.Contains(err.Error(), "cannot resolve registry.k8s.io") || !strings.Contains(err.Error(), "10.10.10.1") {
		t.Fatalf("err = %v, want a DNS hint naming the resolver", err)
	}
}

// The kubeadm config points at the keepalived VIP and carries the detected
// public IP as extra SAN; the bootstrap token never reaches the log.
func TestInitControlPlaneUsesVIPAndRedactsSecrets(t *testing.T) {
	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	f := &fakeVM{written: map[string]string{}, rules: [][2]string{
		{"kubeadm version", "v1.37.1"},
		{"ping_ok=0", "ping=1 dns=1 sysdns=1 http=401"},
	}, stream: []string{
		"[bootstrap-token] Using token: abcdef.0123456789abcdef",
		key,
		"Your Kubernetes control-plane has initialized successfully!",
	}}
	if err := runInit(t, f); err != nil {
		t.Fatal(err)
	}
	cfg := f.written["/tmp/kubeadm-config.yaml"]
	if !strings.Contains(cfg, "controlPlaneEndpoint: 10.10.10.192:6443") {
		t.Errorf("endpoint is not the VIP:\n%s", cfg)
	}
	if !strings.Contains(cfg, "- 203.0.113.7") || !strings.Contains(cfg, "serverTLSBootstrap: true") {
		t.Errorf("kubeadm config misses SAN or serverTLSBootstrap:\n%s", cfg)
	}
	log := strings.Join(f.lines, "\n")
	if strings.Contains(log, "iwna14") || strings.Contains(log, key) {
		t.Errorf("secret in install log:\n%s", log)
	}
}
