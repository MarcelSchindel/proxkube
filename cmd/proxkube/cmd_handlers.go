package main

// cmd_handlers.go — complex CLI command handlers extracted from main.go.
// Simple one-liner commands (status, health, list, ...) live inline in the
// cmdRegistry in main.go; handlers that need their own argument parsing or
// multi-step logic live here.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	upgradepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"

	etcdpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/etcd"
	"github.com/MarcelSchindel/proxkube/internal/lifecycle/vmsnap"
)

// ── cost ──────────────────────────────────────────────────────────────────────

func runCostCLI(cfg runtimeConfig, _ string, _ []string) error {
	data, err := gatherClusterCost(cfg)
	if err != nil {
		return fmt.Errorf("gather cluster cost: %w", err)
	}
	for _, r := range data.Rows {
		memPct := 0.0
		if r.MemMax > 0 {
			memPct = float64(r.MemUsed) / float64(r.MemMax) * 100
		}
		fmt.Printf("%-8s %-24s cpu:%5.1f%%  mem:%s/%s (%.0f%%)  disk:%s/%s\n",
			r.Role, r.Name,
			r.CPUPct,
			fmtBytes(r.MemUsed), fmtBytes(r.MemMax), memPct,
			fmtBytes(r.DiskUsed), fmtBytes(r.DiskMax),
		)
	}
	return nil
}

// ── cert-rotate ───────────────────────────────────────────────────────────────

func runCertRotateCLI(cfg runtimeConfig, _ string, args []string) error {
	confirmed := false
	for _, a := range args {
		if a == "--yes" || a == "-y" {
			confirmed = true
		}
	}
	return runCertRotationCLI(cfg, confirmed)
}

// ── etcd-snap ─────────────────────────────────────────────────────────────────

func runEtcdSnapCLI(cfg runtimeConfig, _ string, args []string) error {
	rest := collectCommandArgs(args, "etcd-snap")
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	switch sub {
	case "create", "":
		return createEtcdSnapshot(cfg, func(l string) { fmt.Println(l) })
	case "list":
		return listEtcdSnapshots(cfg, hasFlag(args, "--json"))
	case "delete":
		name := firstPositional(rest)
		if name == "" {
			return fmt.Errorf("usage: proxkube etcd-snap delete <snapshot-name>")
		}
		if err := deleteEtcdSnapshot(cfg, name); err != nil {
			return err
		}
		fmt.Println("✓ deleted " + name)
		return nil
	case "verify":
		return etcdpkg.VerifySnapshot(cfg, firstPositional(rest), func(l string) { fmt.Println(l) })
	case "download":
		name := firstPositional(rest)
		if len(rest) > 1 && strings.HasPrefix(rest[1], "-") {
			name = "" // what follows belongs to the flag
		}
		return etcdpkg.Download(cfg, name, flagString(rest, "--to"), func(l string) { fmt.Println(l) })
	case "import":
		if firstPositional(rest) == "" {
			return errors.New("usage: proxkube etcd-snap import <file>")
		}
		name, err := etcdpkg.Import(cfg, firstPositional(rest), func(l string) { fmt.Println(l) })
		if err == nil {
			fmt.Println("✓ It can be restored now: proxkube etcd-snap restore " + name)
		}
		return err
	case "restore":
		return runEtcdRestoreCLI(cfg, rest)
	default:
		return fmt.Errorf("unknown etcd-snap subcommand %q — use: create, list [--json], verify [name], download [name] [--to <file>], import <file>, delete <name>, restore <name>", sub)
	}
}

func runEtcdRestoreCLI(cfg runtimeConfig, rest []string) error {
	if len(rest) < 2 {
		return fmt.Errorf("usage: proxkube etcd-snap restore <snapshot-name> [--yes]")
	}
	snapName := rest[1]
	confirmed := false
	for _, a := range rest[2:] {
		if a == "--yes" || a == "-y" {
			confirmed = true
		}
	}
	if !confirmed {
		fmt.Printf("⚠  About to RESTORE etcd from snapshot %s.\n", snapName)
		fmt.Println("   This rolls the cluster back. All changes since the snapshot will be lost.")
		fmt.Print("   Type 'yes' to continue: ")
		var answer string
		_, _ = fmt.Scanln(&answer)
		if strings.TrimSpace(strings.ToLower(answer)) != "yes" {
			fmt.Println("Aborted.")
			return nil
		}
	}
	return restoreEtcdSnapshot(cfg, snapName, func(l string) { fmt.Println(l) })
}

func listEtcdSnapshots(cfg runtimeConfig, asJSON bool) error {
	data, err := gatherEtcdSnapshots(cfg)
	if err != nil {
		return fmt.Errorf("list etcd snapshots: %w", err)
	}
	if asJSON {
		out := make([]map[string]any, 0, len(data.Snapshots))
		for _, s := range data.Snapshots {
			out = append(out, map[string]any{"name": s.Name, "size": s.Size, "time": s.ModTime.Unix(), "created": s.ModTime.Local().Format(time.RFC3339), "copies": len(s.On)})
		}
		return printJSON(out)
	}
	for _, s := range data.Snapshots {
		fmt.Printf("%-50s  %s  %s  on %d of %d control planes\n", s.Name,
			s.ModTime.Local().Format("2006-01-02 15:04:05"),
			fmtBytes(uint64(s.Size)), len(s.On), max(cfg.CPCount, 1))
	}
	return nil
}

// ── vm-snap ───────────────────────────────────────────────────────────────────

func runVMSnapCLI(cfg runtimeConfig, _ string, args []string) error {
	rest := collectCommandArgs(args, "vm-snap")
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	name := firstPositional(rest)
	printLine := func(l string) { fmt.Println(l) }
	switch sub {
	case "list", "":
		return listVMSnapshots(cfg, hasFlag(args, "--json"))
	case "create":
		snapName := safeSnapName("manual")
		if name != "" {
			snapName = name
		}
		desc := "manual snapshot"
		if strings.HasPrefix(snapName, "pre-") {
			desc = "automatic snapshot before a proxkube action"
		}
		if err := createSnapshotAllVMs(cfg, snapName, desc, printLine); err != nil {
			return err
		}
		return prunePreSnapshots(cfg, flagInt(args, "--keep-pre", 0), printLine)
	case "rollback":
		if name == "" {
			return fmt.Errorf("usage: proxkube vm-snap rollback <snapshot-name>")
		}
		return vmsnap.RollbackAllVMs(cfg, name, printLine)
	case "delete":
		if name == "" {
			return fmt.Errorf("usage: proxkube vm-snap delete <snapshot-name>")
		}
		return vmsnap.DeleteSnapshotAllVMs(cfg, name, printLine)
	default:
		return fmt.Errorf("unknown vm-snap subcommand %q — use: list [--json], create [name], rollback <name>, delete <name>", sub)
	}
}

// firstPositional returns the first non-flag argument after the subcommand.
func firstPositional(rest []string) string {
	if len(rest) < 2 {
		return ""
	}
	for _, a := range rest[1:] {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func listVMSnapshots(cfg runtimeConfig, asJSON bool) error {
	data, err := gatherVMSnapshots(cfg)
	if err != nil {
		return fmt.Errorf("list VM snapshots: %w", err)
	}
	if asJSON {
		return printVMSnapJSON(data)
	}
	for _, vm := range data.VMs {
		fmt.Printf("%-30s  %d snapshot(s)\n", vm.VMName, len(vm.Snapshots))
		for _, s := range vm.Snapshots {
			fmt.Printf("  %-36s  %s\n", s.Name, snapTimeFmt(s.SnapTime))
		}
	}
	return nil
}

// flagInt returns the integer value after flag, or def.
func flagInt(args []string, flag string, def int) int {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			if n, err := strconv.Atoi(args[i+1]); err == nil {
				return n
			}
		}
	}
	return def
}

// prunePreSnapshots keeps only the newest keep automatic "pre-" snapshots
// (taken by proxkube Desktop before risky actions). keep <= 0 disables it.
func prunePreSnapshots(cfg runtimeConfig, keep int, onLine func(string)) error {
	if keep <= 0 {
		return nil
	}
	data, err := gatherVMSnapshots(cfg)
	if err != nil {
		return err
	}
	for _, name := range preSnapshotsToPrune(data, keep) {
		if err := vmsnap.DeleteSnapshotAllVMs(cfg, name, onLine); err != nil {
			onLine(fmt.Sprintf("  warn: delete old snapshot %s: %v", name, err))
		}
	}
	return nil
}

// preSnapshotsToPrune returns the names of "pre-" snapshots beyond the newest keep.
func preSnapshotsToPrune(data clusterSnapData, keep int) []string {
	newest := map[string]int64{}
	for _, vm := range data.VMs {
		for _, s := range vm.Snapshots {
			if strings.HasPrefix(s.Name, "pre-") && s.SnapTime > newest[s.Name] {
				newest[s.Name] = s.SnapTime
			}
		}
	}
	names := make([]string, 0, len(newest))
	for n := range newest {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return newest[names[i]] > newest[names[j]] })
	if len(names) <= keep {
		return nil
	}
	return names[keep:]
}

type vmSnapJSONEntry struct {
	Name     string `json:"name"`
	Desc     string `json:"description,omitempty"`
	SnapTime int64  `json:"snaptime"`
}

type vmSnapJSONVM struct {
	VMID      int               `json:"vmid"`
	Name      string            `json:"name"`
	Role      string            `json:"role,omitempty"`
	Error     string            `json:"error,omitempty"`
	Snapshots []vmSnapJSONEntry `json:"snapshots"`
}

func printVMSnapJSON(data clusterSnapData) error {
	out := make([]vmSnapJSONVM, 0, len(data.VMs))
	for _, vm := range data.VMs {
		e := vmSnapJSONVM{VMID: vm.VMID, Name: vm.VMName, Role: vm.Role, Snapshots: []vmSnapJSONEntry{}}
		if vm.Err != nil {
			e.Error = vm.Err.Error()
		}
		for _, s := range vm.Snapshots {
			e.Snapshots = append(e.Snapshots, vmSnapJSONEntry{Name: s.Name, Desc: s.Description, SnapTime: s.SnapTime})
		}
		out = append(out, e)
	}
	b, err := json.MarshalIndent(map[string]any{"vms": out}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

// ── os-upgrade ────────────────────────────────────────────────────────────────

func runOSUpgradeCLI(cfg runtimeConfig, _ string, args []string) error {
	if !hasFlag(args, "--yes") {
		if !stdinIsTerminal() {
			return errors.New("--yes is required without a terminal")
		}
		if !strings.EqualFold(ask(fmt.Sprintf("Update the system of all nodes of %q, one after the other? Type 'yes': ", cfg.ClusterName)), "yes") {
			return errors.New("aborted, nothing was changed")
		}
	}
	return upgradepkg.RollingOSUpgrade(cfg, func(l string) { fmt.Println(l) }, printUpgradeEvent)
}

// ── scale ─────────────────────────────────────────────────────────────────────

func runScaleCLI(cfg runtimeConfig, _ string, args []string) error {
	rest := collectCommandArgs(args, "scale")
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	switch sub {
	case "add":
		return runScaleAdd(cfg, rest)
	case "remove":
		return runScaleRemove(cfg, rest)
	case "prune":
		return runScalePrune(cfg, rest)
	default:
		return fmt.Errorf("usage: proxkube scale add <count> | proxkube scale remove <name> [--force] | proxkube scale prune [--dry-run] [--yes]")
	}
}

func runScaleAdd(cfg runtimeConfig, rest []string) error {
	count := 1
	if len(rest) > 1 {
		_, _ = fmt.Sscanf(rest[1], "%d", &count)
	}
	return scaleOutWorkers(cfg, count, func(l string) { fmt.Println(l) })
}

func runScaleRemove(cfg runtimeConfig, rest []string) error {
	if len(rest) < 2 {
		return fmt.Errorf("usage: proxkube scale remove <worker-name> [--force]")
	}
	workerName := rest[1]
	data, err := gatherScaleData(cfg)
	if err != nil {
		return fmt.Errorf("gather scale data: %w", err)
	}
	for _, w := range data.Workers {
		if w.Name == workerName {
			return scaleInWorker(cfg, w, hasFlag(rest, "--force"), func(l string) { fmt.Println(l) })
		}
	}
	// a machine that was added with node-join has no VM and any name
	nodes, err := allNodeInfos(cfg)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.Name != workerName {
			continue
		}
		if n.Role != "worker" {
			return fmt.Errorf("%s is a control plane, only workers can be removed", workerName)
		}
		return scaleInWorker(cfg, workerNodeInfo{Name: n.Name, Status: n.Status}, hasFlag(rest, "--force"), func(l string) { fmt.Println(l) })
	}
	return fmt.Errorf("worker %q not found", workerName)
}

func runScalePrune(cfg runtimeConfig, rest []string) error {
	dryRun, yes := parsePruneFlags(rest[1:])
	onLine := func(l string) { fmt.Println(l) }
	if dryRun {
		_, err := scalePruneOrphans(cfg, true, onLine)
		return err
	}
	orphans, err := findOrphanVMs(cfg)
	if err != nil {
		return fmt.Errorf("find orphan VMs: %w", err)
	}
	if len(orphans) == 0 {
		onLine("✓ No orphan VMs found — all cluster-named VMs are joined to Kubernetes.")
		return nil
	}
	onLine(fmt.Sprintf("Found %d orphan VM(s) on Proxmox:", len(orphans)))
	for _, o := range orphans {
		onLine(fmt.Sprintf("  - VMID %d  %s", o.VMID, o.Name))
	}
	if !yes {
		fmt.Print("\nDestroy these VMs? [y/N]: ")
		reader := bufio.NewReader(os.Stdin)
		answer, _ := reader.ReadString('\n')
		if strings.ToLower(strings.TrimSpace(answer)) != "y" {
			onLine("Aborted.")
			return nil
		}
	}
	_, err = scalePruneOrphans(cfg, false, onLine)
	return err
}

func parsePruneFlags(flags []string) (dryRun, yes bool) {
	for _, a := range flags {
		switch a {
		case "--dry-run", "-n":
			dryRun = true
		case "--yes", "-y":
			yes = true
		}
	}
	return
}

// ── addon ─────────────────────────────────────────────────────────────────────

func runAddonCLI(cfg runtimeConfig, cfgPath string, args []string) error {
	sub := detectAddonSubcommand(args)
	switch sub {
	case "list":
		return runAddonList(cfg, hasFlag(args, "--json"))
	case "install":
		_, addon, hasAddon := parseAddonActionArgs(args)
		return runAddonInstall(cfg, addon, hasAddon)
	case "check":
		_, addon, _ := parseAddonActionArgs(args)
		return runAddonCheck(cfg, addon, hasFlag(args, "--json"))
	case "remove":
		_, addon, hasAddon := parseAddonActionArgs(args)
		return runAddonRemove(cfg, addon, hasAddon)
	case "upgrade":
		_, addon, hasAddon := parseAddonActionArgs(args)
		return runAddonUpgrade(cfg, addon, hasAddon)
	case "values":
		return runAddonValues(cfg, args)
	case "expose":
		addon, mode, hasArgs := parseAddonExposeArgs(args)
		return runAddonExpose(cfg, cfgPath, addon, mode, hasArgs)
	default:
		return fmt.Errorf("usage: proxkube addon install|check|remove|upgrade|values|list <addon> | expose <addon> <public|tailnet>")
	}
}

// ── gitops ────────────────────────────────────────────────────────────────────

func runGitopsCLI(cfg runtimeConfig, cfgPath string, args []string) error {
	sub := detectGitopsSubcommand(args)
	switch sub {
	case "status", "":
		return runGitopsStatus(cfg, hasFlag(args, "--json"))
	case "sync", "history", "rollback", "auto", "values":
		return runGitopsApps(cfg, sub, args)
	case "setup":
		opts, err := parseGitopsSetupOptions(args)
		if err != nil {
			return fmt.Errorf("parse gitops setup options: %w", err)
		}
		return runGitopsSetup(cfg, cfgPath, opts)
	default:
		return errors.New(gitopsUsage)
	}
}
