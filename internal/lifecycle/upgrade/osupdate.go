package upgrade

import (
	"fmt"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/cluster/ready"
	"github.com/MarcelSchindel/proxkube/internal/core"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	certpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/cert"
)

// osupdate.go – brings the packages of all nodes up to date, one node after the
// other. The Kubernetes packages are held and stay as they are.

// RollingOSUpgrade updates the operating system of every node. emit may be nil.
func RollingOSUpgrade(cfg core.Config, onLine func(string), emit func(Event)) error {
	if emit == nil {
		emit = func(Event) {}
	}
	p := &pipeline{onLine: onLine, emit: emit, actions: realActions(cfg)}
	return p.updateOS()
}

const (
	updateScript = `set -eo pipefail
export DEBIAN_FRONTEND=noninteractive
sudo apt-get update -qq -o DPkg::Lock::Timeout=300
sudo -E apt-get dist-upgrade -y -qq -o DPkg::Lock::Timeout=300 -o Dpkg::Options::=--force-confold
sudo -E apt-get autoremove -y -qq -o DPkg::Lock::Timeout=300
if [ -f /var/run/reboot-required ]; then echo REBOOT; fi
`
	bootIDScript = "cat /proc/sys/kernel/random/boot_id"
	// the connection ends with the reboot, so it is started in the background
	rebootScript = "sudo systemd-run --quiet --on-active=2 systemctl reboot"
)

func (p *pipeline) updateOS() error {
	nodes, err := p.nodes()
	if err != nil {
		return err
	}
	if err := p.copies(); err != nil {
		return fmt.Errorf("%w – nothing was changed", err)
	}
	var order []NodeInfo
	for _, cp := range []bool{false, true} { // workers first: if an update is bad, the control planes are still fine
		for _, n := range nodes {
			if isControlPlane(n) == cp {
				order = append(order, n)
			}
		}
	}
	for i, n := range order {
		ev := Event{T: "upgrade", Idx: i + 1, Total: len(order), Name: n.Name, Role: n.Role}
		p.onLine(fmt.Sprintf("── %s (%s)", n.Name, n.Role))
		if err := p.updateNode(n, order, func(state string) { ev.State = state; p.emit(ev) }); err != nil {
			ev.State, ev.Error = "failed", err.Error()
			p.emit(ev)
			return fmt.Errorf("update %s: %w – the other nodes were not touched", n.Name, err)
		}
		ev.State = "done"
		p.emit(ev)
	}
	p.onLine("✓ All nodes are up to date")
	return nil
}

func (p *pipeline) updateNode(n NodeInfo, all []NodeInfo, state func(string)) error {
	state("packages")
	reboot := false
	err := p.run(n.IP, updateScript, 45*time.Minute, func(l string) {
		if strings.TrimSpace(l) == "REBOOT" {
			reboot = true
			return
		}
		p.onLine("  " + l)
	})
	if err != nil {
		return fmt.Errorf("packages: %w", err)
	}
	if !reboot {
		p.onLine("  ✓ up to date, no restart needed")
		return nil
	}
	if hasElsewhere(n, all) {
		state("drain")
		p.onLine("  → moving the workloads to other nodes")
		defer func() {
			if err := p.uncordon(n.Name); err != nil {
				p.onLine(fmt.Sprintf("  WARN: %s is still closed for new workloads (%v) – kubectl uncordon %s", n.Name, err, n.Name))
			}
		}()
		if err := p.kubectl("drain", n.Name, "--ignore-daemonsets", "--delete-emptydir-data", "--force", "--timeout=10m"); err != nil {
			return fmt.Errorf("drain: %w", err)
		}
	}
	state("restart")
	if err := p.reboot(n); err != nil {
		return err
	}
	if err := p.ready(n.Name, n.Version); err != nil {
		return err
	}
	if err := p.copies(); err != nil {
		return err
	}
	p.onLine("  ✓ " + n.Name + " is back")
	return nil
}

func (p *pipeline) reboot(n NodeInfo) error {
	return p.restart(n, func() error {
		p.onLine("  → restarting")
		if err := p.run(n.IP, rebootScript, time.Minute, func(string) {}); err != nil {
			return fmt.Errorf("restart: %w", err)
		}
		return nil
	})
}

// restart waits until a node really has started anew: it still answers for a
// moment after the command.
func (p *pipeline) restart(n NodeInfo, do func() error) error {
	before, err := p.bootID(n.IP)
	if err != nil {
		return err
	}
	if err := do(); err != nil {
		return err
	}
	for range 60 {
		p.pause(10 * time.Second)
		if now, err := p.bootID(n.IP); err != nil || now == before {
			continue
		}
		if !isControlPlane(n) {
			return nil
		}
		if err := p.run(n.IP, certpkg.ReadyScript, 10*time.Minute, func(l string) { p.onLine("  " + l) }); err != nil {
			return fmt.Errorf("the control plane does not work again: %w", err)
		}
		return nil
	}
	return fmt.Errorf("%s did not come back after the restart", n.Name)
}

func (p *pipeline) bootID(ip string) (string, error) {
	id := ""
	err := p.run(ip, bootIDScript, 30*time.Second, func(l string) {
		if l = strings.TrimSpace(l); l != "" {
			id = l
		}
	})
	if err == nil && id == "" {
		err = fmt.Errorf("%s does not answer", ip)
	}
	return id, err
}

// waitCopies waits until every Longhorn volume has all its copies.
func waitCopies(cfg core.Config, timeout time.Duration) error {
	run := func(args ...string) (string, error) { return kctl.RunTimeout(cfg, 30*time.Second, args...) }
	last := ""
	for deadline := time.Now().Add(timeout); ; time.Sleep(10 * time.Second) {
		vols, err := ready.Volumes(run)
		missing := ready.Incomplete(vols)
		if err == nil && len(missing) == 0 {
			return nil
		}
		last = strings.Join(missing, ", ")
		if err != nil {
			last = err.Error()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("these volumes do not have all their copies: %s", last)
		}
	}
}
