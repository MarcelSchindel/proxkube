package install

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// unfinished.go – what is left when the computer goes off in the middle of an
// installation. Every VM gets a mark in its notes, and the same mark is kept on
// this computer until the installation is finished. Only VMs that have exactly
// this mark, and the name and number of the plan, are removed by the next start.

func newBuildMark(cluster string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails
	return "Made by proxkube for " + cluster + " (" + hex.EncodeToString(b) + ")"
}

// ReadState returns the state of the last installation, all zero without one.
func ReadState(path string) State {
	var s State
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &s) != nil {
		return State{}
	}
	return s
}

// removeUnfinished deletes the VMs of an installation that was cut off and
// returns the others. If a VM that is in the way is not one of them, nothing is
// deleted at all.
func removeUnfinished(ctx context.Context, deps Deps, cfg core.Config, pc proxmox.Client, mark string, vms []proxmox.PlacedVM, r Reporter) ([]proxmox.PlacedVM, error) {
	if mark == "" {
		return vms, nil
	}
	plan := map[int]string{}
	for _, p := range BuildVMPlan(cfg) {
		plan[p.VMID] = p.Name
	}
	var ours, rest []proxmox.PlacedVM
	for _, vm := range vms {
		name, planned := plan[vm.VMID]
		if !planned {
			rest = append(rest, vm)
			continue
		}
		notes, err := pc.VMDescription(ctx, vm.Node, vm.VMID)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(vm.Name) != name || strings.TrimSpace(notes) != mark {
			return vms, nil // the check for conflicts says what is there
		}
		ours = append(ours, vm)
	}
	if len(ours) == 0 {
		return vms, nil
	}
	r.StepEvent(fmt.Sprintf("  - the last installation was cut off: removing its %d unfinished VMs and starting again. The template stays", len(ours)))
	gone := map[int]bool{}
	for _, vm := range ours {
		if err := deps.DestroyVM(cfg, pc, DestroyVM{VMID: vm.VMID, Name: vm.Name, Node: vm.Node}); err != nil {
			return nil, fmt.Errorf("%s (%d) is left over from the last installation and could not be removed: %w. Proxmox may still be copying it, try again in some minutes", vm.Name, vm.VMID, err)
		}
		gone[vm.VMID] = true
	}
	return rest, waitForVMIDsGone(ctx, r, pc, cfg.ProxmoxNode, gone)
}
