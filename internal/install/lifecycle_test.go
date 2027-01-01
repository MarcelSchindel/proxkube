package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// startFake records StartVM calls; one VM reports "already running".
type startFake struct {
	proxmox.Client
	calls []string
}

func (f *startFake) StartVM(_ context.Context, node string, vmid int) error {
	f.calls = append(f.calls, fmt.Sprintf("%s:%d", node, vmid))
	if vmid == 210 {
		return errors.New("VM 210 already running")
	}
	return nil
}

// In a Proxmox cluster every VM must be started on the node it was placed on,
// and an already running VM (re-run after a host reboot) is not an error.
func TestStartVMsUsesPlacementNodeAndToleratesRunning(t *testing.T) {
	cfg := core.Config{
		ClusterName: "k8s", ProxmoxNode: "pve1",
		CPCount: 1, CPVMIDStart: 200, CPIPStart: "10.0.0.200",
		WorkerCount: 1, WorkerVMIDStart: 210, WorkerIPStart: "10.0.0.210",
		CPPveNodes: "pve2", WorkerPveNodes: "pve3",
	}
	f := &startFake{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := StepStartVMs(Deps{})(ctx, cfg, f, Options{}, nopReporter{LineReporter(func(string) {})}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, ","); got != "pve2:200,pve3:210" {
		t.Errorf("StartVM calls = %s", got)
	}
}

// A failed install removes every planned VM even when one removal fails, but
// not the template.
func TestCleanupInstallFailureRemovesAllVMs(t *testing.T) {
	var removed []string
	deps := Deps{
		DestroyVM: func(_ core.Config, _ proxmox.Client, vm DestroyVM) error {
			removed = append(removed, fmt.Sprintf("%d@%s %s", vm.VMID, vm.Node, vm.Name))
			if vm.VMID == 200 {
				return errors.New("vm locked")
			}
			return nil
		},
	}
	cfg := core.Config{ClusterName: "k", TemplateVMID: 9000, ProxmoxNode: "pve1", CPCount: 2, CPVMIDStart: 200, CPPveNodes: "pve2",
		WorkerCount: 1, WorkerVMIDStart: 210, CPIPStart: "10.0.0.1", WorkerIPStart: "10.0.0.9"}
	r := &sinkReporter{nopReporter: nopReporter{LineReporter(func(string) {})}}
	err := cleanupInstallFailure(deps, cfg, nil, r)
	if err == nil || !strings.Contains(err.Error(), "vm locked") {
		t.Errorf("err = %v, want the first removal error", err)
	}
	if got := strings.Join(removed, ","); got != "200@pve2 k-cp-1,201@pve2 k-cp-2,210@pve1 k-worker-1" {
		t.Errorf("removed = %s (must go on after a failure, without the template)", got)
	}
	// only VMs that are really gone are reported as removed to the Desktop view
	var gone []int
	for _, ev := range r.events {
		if ev.T == "vm" && ev.State == "removed" {
			gone = append(gone, ev.VMID)
		}
	}
	if fmt.Sprint(gone) != "[201 210]" {
		t.Errorf("removed events = %v, want [201 210]", gone)
	}
}

type emptyHost struct{ proxmox.Client }

func (emptyHost) ListQemuVMs(context.Context, string) ([]proxmox.VMStatus, error) { return nil, nil }

// A finished template survives a failed install, half a template must not:
// the next attempt would take it for a finished one.
func TestFailedTemplateIsRemoved(t *testing.T) {
	var removed []int
	deps := Deps{
		CreateTemplateOnProxmox: func(core.Config) error { return errors.New("importdisk") },
		DestroyVM: func(_ core.Config, _ proxmox.Client, vm DestroyVM) error {
			removed = append(removed, vm.VMID)
			return nil
		},
	}
	cfg := core.Config{TemplateVMID: 9000, ProxmoxNode: "pve1", RawEnv: map[string]string{"TEMPLATE_AUTO_CREATE": "true"}}
	r := nopReporter{LineReporter(func(string) {})}
	err := StepTemplateExists(deps)(context.Background(), cfg, emptyHost{}, Options{}, r)
	if err == nil || fmt.Sprint(removed) != "[9000]" {
		t.Errorf("err = %v, removed = %v", err, removed)
	}
}

type liveHost struct {
	proxmox.Client
	vms []proxmox.VMStatus
}

func (h liveHost) ListNodes(context.Context) ([]proxmox.NodeStatus, error) {
	return []proxmox.NodeStatus{{Node: "pve", Status: "online"}}, nil
}
func (h liveHost) ListQemuVMs(context.Context, string) ([]proxmox.VMStatus, error) {
	return h.vms, nil
}

// "install" on a cluster that is already there, or next to a VM that has one of
// the numbers, must not touch anything. It used to delete all of them.
func TestInstallNeverDeletesWhatWasThereBefore(t *testing.T) {
	cfg := core.Config{ClusterName: "k", ProxmoxNode: "pve", CPCount: 1, CPVMIDStart: 200, CPIPStart: "10.0.0.1", TemplateVMID: 9000,
		KubeconfigPath: t.TempDir() + "/kubeconfig", RawEnv: map[string]string{"TEMPLATE_AUTO_CREATE": "false"}}
	for name, vms := range map[string][]proxmox.VMStatus{
		"running cluster": {{VMID: 200, Name: "k-cp-1", Status: "running"}},
		"foreign VM":      {{VMID: 200, Name: "nas", Status: "running"}},
		"other number":    {{VMID: 777, Name: "k-cp-1", Status: "running"}},
		"no template":     nil,
	} {
		deps := Deps{
			DestroyVM:            func(core.Config, proxmox.Client, DestroyVM) error { t.Errorf("%s: a VM was deleted", name); return nil },
			DestroyVMPlan:        func(core.Config) []DestroyVM { t.Errorf("%s: asked what to delete", name); return nil },
			PveSSH:               func(core.Config, string) (string, error) { return "", nil },
			DetectProxmoxStorage: func(core.Config) (string, error) { return "local-lvm", nil },
			DetectHostNetwork:    func(core.Config) (string, string, string, error) { return "10.0.0", "24", "10.0.0.254", nil },
			DetectHostDNS:        func(core.Config) string { return "1.1.1.1" },
			EnvBool:              func(core.Config, string, bool) bool { return false },
		}
		dir := t.TempDir()
		cfg.ProxmoxSSHKey, cfg.TemplateSSHKeyFile = dir+"/id", dir+"/id.pub"
		for _, f := range []string{dir + "/id", dir + "/id.pub"} {
			if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r := &sinkReporter{nopReporter: nopReporter{LineReporter(func(string) {})}}
		if err := Run(cfg, dir+"/k.env", Options{}, r, liveHost{vms: vms}, deps); err == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(err.Error(), "preflight") == (name == "no template") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
