package install

import (
	"context"
	"errors"
	"fmt"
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

// A failed install removes every planned VM even when one removal fails, and
// the auto-created template only when asked to.
func TestCleanupInstallFailureRemovesAllVMs(t *testing.T) {
	var removed []string
	deps := Deps{
		DestroyVMPlan: func(core.Config) []DestroyVM {
			return []DestroyVM{{VMID: 191, Node: "pve2"}, {VMID: 200, Node: "pve2"}, {VMID: 210, Node: "pve1"}}
		},
		DestroyVMByID: func(_ core.Config, _ proxmox.Client, vmid int, node string) error {
			removed = append(removed, fmt.Sprintf("%d@%s", vmid, node))
			if vmid == 200 {
				return errors.New("vm locked")
			}
			return nil
		},
	}
	cfg := core.Config{TemplateVMID: 9000, ProxmoxNode: "pve1"}
	r := &sinkReporter{nopReporter: nopReporter{LineReporter(func(string) {})}}
	err := cleanupInstallFailure(deps, cfg, nil, false, r)
	if err == nil || !strings.Contains(err.Error(), "vm locked") {
		t.Errorf("err = %v, want the first removal error", err)
	}
	if got := strings.Join(removed, ","); got != "191@pve2,200@pve2,210@pve1" {
		t.Errorf("removed = %s (must go on after a failure, without the template)", got)
	}
	// only VMs that are really gone are reported as removed to the Desktop view
	var gone []int
	for _, ev := range r.events {
		if ev.T == "vm" && ev.State == "removed" {
			gone = append(gone, ev.VMID)
		}
	}
	if fmt.Sprint(gone) != "[191 210]" {
		t.Errorf("removed events = %v, want [191 210]", gone)
	}
	removed = nil
	_ = cleanupInstallFailure(deps, cfg, nil, true, r)
	if !strings.HasSuffix(strings.Join(removed, ","), "9000@pve1") {
		t.Errorf("auto-created template not removed: %v", removed)
	}
}
