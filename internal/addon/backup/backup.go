// Package backup manages etcd and VM snapshot backup schedules.
// All SSH dependencies are injected via the Deps struct.
package backup

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/lifecycle/etcd"
)

// ── deps ──────────────────────────────────────────────────────────────────────

// Deps holds every SSH function the backup package needs.
type Deps struct {
	// VMSSh runs a command on a VM via SSH and returns stdout.
	VMSSh func(cfg core.Config, ip, cmd string) (string, error)

	// PVESSh runs a command on the Proxmox host via SSH and returns stdout.
	PVESSh func(cfg core.Config, cmd string) (string, error)

	// WriteRemoteFile uploads content to a remote path on a VM via SSH.
	WriteRemoteFile func(cfg core.Config, ip, remotePath, content, mode string) error
}

// ── schedule record ───────────────────────────────────────────────────────────

// Kind identifies whether a backup target is etcd or a Proxmox VM.
type Kind int

const (
	KindEtcd Kind = iota
	KindVM
)

// String returns a human-readable name for the kind.
func (k Kind) String() string {
	switch k {
	case KindEtcd:
		return "etcd"
	case KindVM:
		return "vm"
	}
	return "?"
}

// Status holds the probed state of a single backup schedule.
type Status struct {
	Kind       Kind
	Host       string // where the cron runs ("cp-1 10.10.10.200" or "pve proxmox.host")
	Installed  bool
	Schedule   string // the cron expression currently in place, if any
	Retention  int    // N — newest to keep; 0 if unknown
	ScriptPath string // absolute path to the runner script on the remote
	Err        string // non-empty if probing failed
}

// The scripts (the one for etcd is etcd.SaveScript) are kept in one place and installed idempotently.
// They are deliberately self-contained — no dependency on proxkube itself
// being present on the node, so cron keeps working after a proxkube upgrade
// or even if the binary is removed.

const vmBackupScript = `#!/usr/bin/env bash
# proxkube-backup-vm.sh  — managed by proxkube, do not edit
set -euo pipefail

CLUSTER="${1:-k8s}"
RETENTION="${2:-4}"
SNAP_PREFIX="${3:-auto}"
SNAP_NAME="${SNAP_PREFIX}-$(date -u +%Y%m%d-%H%M%S)"
NODE="$(hostname)"

echo "$(date -u +%FT%TZ)  starting vm snapshot run — cluster=${CLUSTER} retention=${RETENTION}"

# Collect VMIDs belonging to the cluster (name starts with "<cluster>-")
VMIDS=$(qm list | awk -v c="${CLUSTER}-" 'NR>1 && $2 ~ "^"c {print $1}')

if [ -z "${VMIDS}" ]; then
  echo "$(date -u +%FT%TZ)  no VMs matched prefix ${CLUSTER}-"
  exit 0
fi

for VMID in ${VMIDS}; do
  NAME=$(qm list | awk -v v="${VMID}" 'NR>1 && $1==v {print $2}')
  # frozen together, VMs with Longhorn wait for each other for ever
  if ! qm config "${VMID}" | grep -q '^agent:.*freeze-fs[a-z-]*=0'; then
    qm set "${VMID}" --agent enabled=1,freeze-fs-on-backup=0 >/dev/null || { echo "$(date -u +%FT%TZ)  WARN: no snapshot of ${NAME}, it could freeze the cluster" >&2; continue; }
  fi
  if qm snapshot "${VMID}" "${SNAP_NAME}" --description "proxkube automated backup" 2>&1; then
    echo "$(date -u +%FT%TZ)  snapshot ${NAME} (${VMID}) → ${SNAP_NAME}"
  else
    echo "$(date -u +%FT%TZ)  WARN: snapshot failed for ${NAME} (${VMID})" >&2
    continue
  fi

  # Retention: delete all but the N newest snapshots whose name begins with ${SNAP_PREFIX}-
  OLD=$(qm listsnapshot "${VMID}" 2>/dev/null \
          | awk '/^'"${SNAP_PREFIX}"'-/ {print $1}' \
          | sort -r \
          | awk "NR > ${RETENTION}")
  for SN in ${OLD}; do
    if qm delsnapshot "${VMID}" "${SN}" 2>&1; then
      echo "$(date -u +%FT%TZ)  retention: removed ${NAME} snapshot ${SN}"
    fi
  done
done
`

// ── install / remove ──────────────────────────────────────────────────────────

const (
	etcdScriptRemotePath = etcd.SaveScriptPath
	EtcdCronRemotePath   = "/etc/cron.d/proxkube-backup-etcd"
	etcdLogRemotePath    = "/var/log/proxkube-backup-etcd.log"

	vmScriptRemotePath = "/usr/local/bin/proxkube-backup-vm.sh"
	VMCronRemotePath   = "/etc/cron.d/proxkube-backup-vm"
	vmLogRemotePath    = "/var/log/proxkube-backup-vm.log"
)

// ApplyEtcdSchedule installs the script + /etc/cron.d entry on every control
// plane: each one saves its own etcd, so backups survive the loss of a host.
// schedule must be a valid 5-field cron expression (minute hour dom month dow).
func ApplyEtcdSchedule(deps Deps, cfg core.Config, schedule string, retention int, onLine func(string)) error {
	if err := ValidateCronExpr(schedule); err != nil {
		return err
	}
	if retention < 1 {
		return fmt.Errorf("retention must be ≥ 1 (got %d)", retention)
	}
	dir := cfg.ETCDBackupDir
	if dir == "" {
		dir = "/var/lib/etcd-backups"
	}
	cronLine := fmt.Sprintf(
		"SHELL=/bin/bash\nPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n"+
			"%s root %s %s %d >> %s 2>&1\n",
		schedule, etcdScriptRemotePath, dir, retention, etcdLogRemotePath)
	for _, ip := range etcd.ControlPlanes(cfg) {
		onLine(fmt.Sprintf("→ Writing %s and %s on %s", etcdScriptRemotePath, EtcdCronRemotePath, ip))
		if err := deps.WriteRemoteFile(cfg, ip, etcdScriptRemotePath, etcd.SaveScript, "755"); err != nil {
			return fmt.Errorf("write script on %s: %w", ip, err)
		}
		if err := deps.WriteRemoteFile(cfg, ip, EtcdCronRemotePath, cronLine, "644"); err != nil {
			return fmt.Errorf("write cron on %s: %w", ip, err)
		}
	}
	onLine("✓ etcd backup schedule installed")
	return nil
}

// RemoveEtcdSchedule removes the /etc/cron.d entry from all control planes (script is kept).
func RemoveEtcdSchedule(deps Deps, cfg core.Config, onLine func(string)) error {
	for _, ip := range etcd.ControlPlanes(cfg) {
		onLine(fmt.Sprintf("→ Removing %s on %s", EtcdCronRemotePath, ip))
		if _, err := deps.VMSSh(cfg, ip, "sudo rm -f "+install.ShellEscape(EtcdCronRemotePath)); err != nil {
			return fmt.Errorf("%s: %w", ip, err)
		}
	}
	onLine("✓ etcd backup schedule removed (script kept at " + etcdScriptRemotePath + ")")
	return nil
}

// ApplyVMSchedule installs the VM snapshot script + cron entry on the Proxmox host.
func ApplyVMSchedule(deps Deps, cfg core.Config, schedule string, retention int, prefix string, onLine func(string)) error {
	if err := ValidateCronExpr(schedule); err != nil {
		return err
	}
	if retention < 1 {
		return fmt.Errorf("retention must be ≥ 1 (got %d)", retention)
	}
	if strings.TrimSpace(prefix) == "" {
		prefix = "auto"
	}

	onLine("→ Writing " + vmScriptRemotePath + " on Proxmox host")
	if _, err := deps.PVESSh(cfg, fmt.Sprintf("cat > %s <<'PROXKUBE_EOF'\n%sPROXKUBE_EOF\nchmod 755 %s",
		vmScriptRemotePath, vmBackupScript, vmScriptRemotePath)); err != nil {
		return fmt.Errorf("write script: %w", err)
	}
	cronLine := fmt.Sprintf(
		"SHELL=/bin/bash\nPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n"+
			"%s root %s %s %d %s >> %s 2>&1\n",
		schedule, vmScriptRemotePath, cfg.ClusterName, retention, prefix, vmLogRemotePath)

	onLine("→ Writing " + VMCronRemotePath)
	if _, err := deps.PVESSh(cfg, fmt.Sprintf("cat > %s <<'PROXKUBE_EOF'\n%sPROXKUBE_EOF\nchmod 644 %s",
		VMCronRemotePath, cronLine, VMCronRemotePath)); err != nil {
		return fmt.Errorf("write cron: %w", err)
	}
	onLine("✓ VM backup schedule installed")
	return nil
}

// RemoveVMSchedule removes the VM cron entry from the Proxmox host (script kept).
func RemoveVMSchedule(deps Deps, cfg core.Config, onLine func(string)) error {
	onLine("→ Removing " + VMCronRemotePath + " on Proxmox host")
	if _, err := deps.PVESSh(cfg, fmt.Sprintf("rm -f %s", install.ShellEscape(VMCronRemotePath))); err != nil {
		return err
	}
	onLine("✓ VM backup schedule removed (script kept at " + vmScriptRemotePath + ")")
	return nil
}

// ── probing ───────────────────────────────────────────────────────────────────

// GatherSchedule returns the current state of both backup schedules.
func GatherSchedule(deps Deps, cfg core.Config) ([]Status, error) {
	return []Status{gatherEtcd(deps, cfg), probeStatus(
		KindVM, "pve "+cfg.ProxmoxHost, VMCronRemotePath, vmScriptRemotePath,
		func(cmd string) (string, error) { return deps.PVESSh(cfg, cmd) },
	)}, nil
}

// gatherEtcd reads the etcd schedule from all control planes. A schedule that
// an older version put on the first one only is reported as incomplete.
func gatherEtcd(deps Deps, cfg core.Config) Status {
	var out Status
	missing := 0
	for i, ip := range etcd.ControlPlanes(cfg) {
		s := probeStatus(KindEtcd, fmt.Sprintf("cp-%d %s", i+1, ip), EtcdCronRemotePath, etcdScriptRemotePath,
			func(cmd string) (string, error) { return deps.VMSSh(cfg, ip, cmd) })
		if s.Err == "" && !s.Installed {
			missing++
		}
		switch {
		case i == 0:
			out = s
		case s.Installed && !out.Installed:
			s.Err = out.Err
			out = s
		case out.Err == "" && s.Err != "":
			out.Err = s.Host + ": " + s.Err
		}
	}
	if out.Installed && missing > 0 && out.Err == "" {
		out.Err = "The etcd schedule does not run on every control plane yet. Save it again."
	}
	return out
}

func probeStatus(kind Kind, host, cronPath, scriptPath string,
	runSSH func(string) (string, error)) Status {
	s := Status{Kind: kind, Host: host, ScriptPath: scriptPath}
	out, err := runSSH(fmt.Sprintf(
		"sudo test -f %s && sudo cat %s || echo __absent__",
		install.ShellEscape(cronPath), install.ShellEscape(cronPath)))
	if err != nil {
		s.Err = err.Error()
		return s
	}
	if strings.Contains(out, "__absent__") {
		return s
	}
	s.Installed = true
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") ||
			strings.HasPrefix(line, "SHELL=") || strings.HasPrefix(line, "PATH=") {
			continue
		}
		// expected: "m h dom mon dow root /path/script arg1 arg2 ..."
		fields := strings.Fields(line)
		if len(fields) < 7 {
			continue
		}
		s.Schedule = strings.Join(fields[0:5], " ")
		// retention is the 2nd positional arg to the script (after user + script path + <dir or cluster>)
		// etcd: user script backup_dir retention
		// vm:   user script cluster   retention prefix
		if len(fields) >= 9 {
			r := 0
			_, _ = fmt.Sscanf(fields[8], "%d", &r)
			s.Retention = r
		}
		break
	}
	return s
}

// ── helpers ───────────────────────────────────────────────────────────────────

// ValidateCronExpr checks that the expression has exactly 5 whitespace-separated
// fields. It does not enforce legal values — cron will complain if e.g. month=13.
func ValidateCronExpr(s string) error {
	fields := strings.Fields(s)
	if len(fields) != 5 {
		return fmt.Errorf("cron expression must have 5 fields (min hour dom mon dow), got %q", s)
	}
	return nil
}

// ParseScheduleFlags extracts --schedule and --keep flags from args.
func ParseScheduleFlags(args []string, defaultSched string, defaultKeep int) (string, int) {
	sched := defaultSched
	keep := defaultKeep
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--schedule" && i+1 < len(args):
			sched = args[i+1]
			i++
		case strings.HasPrefix(a, "--schedule="):
			sched = strings.TrimPrefix(a, "--schedule=")
		case a == "--keep" && i+1 < len(args):
			_, _ = fmt.Sscanf(args[i+1], "%d", &keep)
			i++
		case strings.HasPrefix(a, "--keep="):
			_, _ = fmt.Sscanf(strings.TrimPrefix(a, "--keep="), "%d", &keep)
		}
	}
	return sched, keep
}

// RunCLI is the entry point for the backup-schedule subcommand.
func RunCLI(deps Deps, cfg core.Config, args []string) error {
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "", "status":
		items, err := GatherSchedule(deps, cfg)
		if err != nil {
			return err
		}
		if slices.Contains(args, "--json") {
			return printStatusJSON(items)
		}
		fmt.Println("Backup schedule — " + cfg.ClusterName)
		for _, it := range items {
			state := "disabled"
			if it.Installed {
				state = fmt.Sprintf("enabled  schedule=%q  retention=%d", it.Schedule, it.Retention)
			}
			fmt.Printf("  %-5s  %s\n    %s\n", it.Kind.String(), it.Host, state)
			if it.Err != "" {
				fmt.Printf("    error: %s\n", it.Err)
			}
		}
		return nil
	case "enable-etcd":
		schedule, retention := ParseScheduleFlags(args[1:], "0 3 * * *", 7)
		return ApplyEtcdSchedule(deps, cfg, schedule, retention, func(l string) { fmt.Println(l) })
	case "disable-etcd":
		return RemoveEtcdSchedule(deps, cfg, func(l string) { fmt.Println(l) })
	case "enable-vm":
		schedule, retention := ParseScheduleFlags(args[1:], "0 4 * * 0", 4)
		return ApplyVMSchedule(deps, cfg, schedule, retention, "auto", func(l string) { fmt.Println(l) })
	case "disable-vm":
		return RemoveVMSchedule(deps, cfg, func(l string) { fmt.Println(l) })
	}
	return fmt.Errorf("unknown backup-schedule subcommand %q — use: status, enable-etcd, disable-etcd, enable-vm, disable-vm", sub)
}

func printStatusJSON(items []Status) error {
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, map[string]any{"kind": it.Kind.String(), "host": it.Host, "installed": it.Installed, "schedule": it.Schedule, "keep": it.Retention, "error": it.Err})
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
