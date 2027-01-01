package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/MarcelSchindel/proxkube/internal/addon/values"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

// version and commit are set at build time (-ldflags "-X main.version=… -X main.commit=…").
var (
	version = "dev"
	commit  = ""
)

// versionString is what `proxkube version` prints, e.g. "proxkube 1.4.10 (7fe28ea)".
func versionString() string {
	if commit == "" {
		return "proxkube " + version
	}
	return fmt.Sprintf("proxkube %s (%s)", version, commit)
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "proxkube: %v\n", err)
		os.Exit(1)
	}
}

// cmdDef describes a CLI command: its handler and whether config loading is required.
type cmdDef struct {
	// run receives (cfg, cfgPath, args). cfg is zero-value when skipCfg=true.
	run     func(cfg runtimeConfig, cfgPath string, args []string) error
	skipCfg bool
}

// cmdRegistry maps command names to their definitions.
// Aliases point to the same handler function.
// Complex handlers (multi-step, own arg parsing) live in cmd_handlers.go.
var cmdRegistry = map[string]cmdDef{
	// ── observability ──────────────────────────────────────────────────────────
	"status":       {run: func(cfg runtimeConfig, _ string, args []string) error { return runStatus(cfg, hasFlag(args, "--json")) }},
	"list":         {run: func(cfg runtimeConfig, _ string, _ []string) error { return runList(cfg) }},
	"cluster-info": {run: func(cfg runtimeConfig, _ string, _ []string) error { return runClusterInfo(cfg) }},
	"health": {run: func(cfg runtimeConfig, _ string, args []string) error {
		if hasFlag(args, "--json") {
			d, err := gatherHealthData(cfg)
			return printChecks(d.sections, err)
		}
		return runHealth(cfg)
	}},
	"audit":      {run: func(cfg runtimeConfig, _ string, args []string) error { return runAudit(cfg, parseAuditArgs(args)) }},
	"check-urls": {run: func(cfg runtimeConfig, _ string, _ []string) error { return runCheckURLs(cfg) }},
	"diagram":    {run: func(cfg runtimeConfig, _ string, _ []string) error { return runDiagram(cfg) }},
	"secrets": {run: func(cfg runtimeConfig, _ string, args []string) error {
		if hasFlag(args, "--json") {
			return runSecretsJSON(cfg)
		}
		return runSecrets(cfg)
	}},
	"check-updates":     {run: func(cfg runtimeConfig, cfgPath string, _ []string) error { return runCheckUpdates(cfg, cfgPath) }},
	"setup-update-cron": {run: func(cfg runtimeConfig, cfgPath string, _ []string) error { return runSetupUpdateCron(cfg, cfgPath) }},
	"cost":              {run: runCostCLI},

	// ── security ───────────────────────────────────────────────────────────────
	"security": {run: func(cfg runtimeConfig, _ string, args []string) error {
		if hasFlag(args, "--json") {
			d, err := gatherSecurityData(cfg)
			return printChecks(d.sections, err)
		}
		return runSecurityOverview(cfg)
	}},
	"doctor": {run: func(cfg runtimeConfig, _ string, args []string) error {
		if hasFlag(args, "--json") {
			d, err := gatherDoctorData(cfg)
			return printChecks(d.sections, err)
		}
		return runDoctorCLI(cfg)
	}},

	// ── maintenance ────────────────────────────────────────────────────────────
	"cert-rotate": {run: runCertRotateCLI},
	"cert-renew":  {run: runCertRotateCLI}, // alias
	"backup-schedule": {run: func(cfg runtimeConfig, _ string, args []string) error {
		return runBackupScheduleCLI(cfg, collectCommandArgs(args, "backup-schedule"))
	}},
	"upgrade":           {run: runUpgradeCLI},
	"upgrade-preflight": {run: func(cfg runtimeConfig, _ string, _ []string) error { return runUpgradePreflightCLI(cfg) }},
	"etcd-snap":         {run: runEtcdSnapCLI},
	"vm-snap":           {run: runVMSnapCLI},

	// ── cluster lifecycle ──────────────────────────────────────────────────────
	"install": {run: func(cfg runtimeConfig, cfgPath string, args []string) error {
		return runInstallNative(cfg, cfgPath, parseInstallOptions(args))
	}},
	"setup": {run: func(cfg runtimeConfig, cfgPath string, args []string) error {
		return runInstallNative(cfg, cfgPath, parseInstallOptions(args))
	}}, // alias
	"destroy": {run: func(cfg runtimeConfig, cfgPath string, _ []string) error { return runDestroy(cfg, cfgPath) }},
	"scale":   {run: runScaleCLI},

	// ── addon / gitops ─────────────────────────────────────────────────────────
	"addon":  {run: runAddonCLI},
	"gitops": {run: runGitopsCLI},
	"app":    {run: runAppCLI},
	"ha":     {run: runHACLI},
	"logs": {run: func(cfg runtimeConfig, _ string, args []string) error {
		addon, tail, hasAddon := parseLogsArgs(args)
		return runLogs(cfg, addon, tail, hasAddon)
	}},
	"vault": {run: func(cfg runtimeConfig, _ string, args []string) error { return runVault(cfg, parseVaultArgs(args)) }},

	// ── no-config commands ─────────────────────────────────────────────────────
	"init":             {skipCfg: true, run: func(_ runtimeConfig, _ string, args []string) error { return runInit(args) }},
	"completion":       {skipCfg: true, run: func(_ runtimeConfig, _ string, args []string) error { return runCompletion(args) }},
	"update":           {skipCfg: true, run: func(_ runtimeConfig, _ string, args []string) error { return runSelfUpdate(args) }},
	"config-schema":    {skipCfg: true, run: func(_ runtimeConfig, _ string, _ []string) error { return runConfigSchema() }},
	"hetzner":          {skipCfg: true, run: func(_ runtimeConfig, cfgPath string, args []string) error { return runHetznerCLI(cfgPath, args) }},
	"mcp":              {skipCfg: true, run: func(_ runtimeConfig, cfgPath string, args []string) error { return runMCP(cfgPath, args) }},
	"app-catalog":      {skipCfg: true, run: func(_ runtimeConfig, _ string, _ []string) error { return runAppCatalog() }},
	"cert-status":      {run: func(cfg runtimeConfig, _ string, _ []string) error { return runCertStatus(cfg) }},
	"addon-outdated":   {run: func(cfg runtimeConfig, _ string, _ []string) error { return runAddonOutdated(cfg) }},
	"vm-resize":        {run: func(cfg runtimeConfig, _ string, args []string) error { return runVMResize(cfg, args) }},
	"velero-check":     {run: func(cfg runtimeConfig, _ string, args []string) error { return runVeleroCheck(cfg, args) }},
	"node-join":        {run: func(cfg runtimeConfig, _ string, args []string) error { return runNodeJoin(cfg, args) }},
	"uptime-kuma-sync": {run: func(cfg runtimeConfig, _ string, _ []string) error { return runUptimeKumaSync(cfg) }},
	"mobile":           {run: func(cfg runtimeConfig, _ string, args []string) error { return runMobile(cfg, args) }},
	"addon-deps":       {run: func(cfg runtimeConfig, _ string, _ []string) error { return runAddonDeps(cfg) }},
}

func run(args []string) error {
	switch {
	case len(args) == 0:
		return runMenuAndDispatch(args)
	case args[0] == "help" || args[0] == "--help" || args[0] == "-h":
		printHelp()
		return nil
	case args[0] == "version" || args[0] == "--version" || args[0] == "-v":
		fmt.Println(versionString())
		return nil
	}

	command := detectCommand(args)
	if command == "" {
		return runMenuAndDispatch(args)
	}

	def, ok := cmdRegistry[command]
	if !ok {
		return fmt.Errorf("unknown command '%s' — run 'proxkube help' for usage", command)
	}

	cfgPath := detectConfigPath(args)
	setValuesConfigPath(cfgPath)
	var cfg runtimeConfig
	if !def.skipCfg {
		var err error
		cfg, err = loadRuntimeConfig(cfgPath)
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("config %s not found – create it with: proxkube init %s", cfgPath, cfgPath)
		}
		if err != nil {
			return err
		}
		cfg = useLivingHost(cfg, hostAnswers)
		exportKubeconfig(cfg)
	}
	return def.run(cfg, cfgPath, args)
}

func runMenuAndDispatch(args []string) error {
	cfgPath := detectConfigPath(args)
	if cfgPath != "" {
		// an explicitly named config must exist – otherwise say how to create it
		if _, err := os.Stat(cfgPath); err != nil {
			return fmt.Errorf("config %s not found – create it with: proxkube init %s", cfgPath, cfgPath)
		}
	}
	if cfgPath == "" {
		if detected, err := autoDetectConfig(); err == nil {
			cfgPath = detected
		}
	}
	setValuesConfigPath(cfgPath)
	cfg, cfgErr := loadRuntimeConfig(cfgPath)
	cfgLoaded := cfgErr == nil
	if cfgLoaded {
		cfg = useLivingHost(cfg, hostAnswers)
		exportKubeconfig(cfg)
	}

	action, err := runMainMenu(cfg, cfgPath, cfgLoaded)
	if err != nil {
		return err
	}

	if action == "" || action == "exit" {
		return nil
	}
	if !cfgLoaded {
		return cfgErr
	}
	menuActions := map[string]func() error{
		"install":           func() error { return runInstallNative(cfg, cfgPath, installOptions{}) },
		"reinstall":         func() error { return runInstallNative(cfg, cfgPath, installOptions{Reinstall: true}) },
		"destroy":           func() error { return runDestroy(cfg, cfgPath) },
		"status":            func() error { return runStatus(cfg, false) },
		"health":            func() error { return runHealth(cfg) },
		"list":              func() error { return runList(cfg) },
		"addon":             func() error { return runAddonList(cfg, false) },
		"gitops":            func() error { return runGitopsStatus(cfg, false) },
		"logs":              func() error { return runLogs(cfg, "", 100, false) },
		"security":          func() error { return runSecurityOverview(cfg) },
		"doctor":            func() error { return runDoctorCLI(cfg) },
		"cert-rotate":       func() error { return runCertRotationCLI(cfg, false) },
		"backup-schedule":   func() error { return runBackupScheduleCLI(cfg, []string{"status"}) },
		"upgrade-preflight": func() error { return runUpgradePreflightCLI(cfg) },
	}
	if fn, ok := menuActions[action]; ok {
		return fn()
	}
	return fmt.Errorf("unknown menu action: %s", action)
}

func printHelp() { fmt.Println(helpText) }

// helpText is also the source of the shell completion.
const helpText = `proxkube — Kubernetes cluster manager for Proxmox

Usage:
  proxkube init                  create a config (~/.config/proxkube/proxkube.env)
  proxkube                       open interactive TUI menu
  proxkube --config k8s.env      open menu with specific config
  proxkube <command> [flags]     run command directly

Cluster Management:
  init         Create a commented config
  install      Create a new cluster
  reinstall    Tear down and recreate cluster
  destroy      Delete all cluster VMs
  scale        Add or remove worker nodes  (add <n> | remove <name> [--force] | prune [--dry-run] [--yes])
  upgrade            Kubernetes upgrade, node by node  (--plan [--json] | --to v1.38.0 [--yes])
  upgrade-preflight  Scan for deprecated APIs, node readiness, kubelet version skew

Monitoring:
  status     Show node and workload overview
  health     Run health checks
  audit      Non-destructive cluster audit  (--json | --out <dir>)
  cost       Show Proxmox CPU / memory / disk usage per VM
  cluster-info  Kubernetes version, API endpoint, nodes
  list       List known clusters
  secrets    Show generated secrets (passwords, URLs, tokens)

Security:
  security   Show Security Overview — PSA, TLS, Kyverno, backups (see SECURITY.md)

Diagnostics:
  doctor     Pre-flight checks — Proxmox API, template, storage, VMID/IP, DNS

Maintenance:
  etcd-snap        Manage etcd snapshots  (create | list | verify [name] | delete <name> | restore <name> [--yes])
  vm-snap          Manage VM snapshots    (list | create [name])
  cert-rotate      Renew kubeadm certificates on all control planes  [--yes]  (alias: cert-renew)
  backup-schedule  Schedule etcd + VM snapshots via cron  (status | enable-etcd | disable-etcd | enable-vm | disable-vm)

Applications:
  addon      Manage addons  (install | remove | upgrade | values | list <addon> | expose <addon> <public|tailnet>)
  mobile     iPhone app: address, QR code and access code  (new-code = log out all devices)
  vault      HashiCorp Vault bootstrap / unseal  (init [--export <file>] | unseal [--from <file>] | status | auto-unseal <enable|disable> [--schedule "*/1 * * * *"])

GitOps:
  gitops     Manage GitOps / ArgoCD  (status | setup | sync | history | rollback | values)
  logs       Stream addon logs

Other:
  diagram      Print ASCII cluster diagram
  check-urls   Validate addon ingress URLs
  check-updates Check for Kubernetes version drift
  setup-update-cron  Run check-updates weekly via cron on this machine (writes /etc/cron.d, needs root)
  completion   Generate shell completion  (bash | zsh | fish)
  config-schema Print all config keys (type, label, description) as JSON
  addon-deps   Print the addon dependency graph as JSON
  vm-resize    Change RAM/vCPUs of a cluster VM  <node> --memory MB --cores N  | --list --json
  node-join    Add a non-Proxmox machine (Ubuntu/Debian) as worker  --host <ip> --user <u> --name <node>
  velero-check Test-restore a namespace from the newest Velero backup  --namespace <ns>
  uptime-kuma-sync Add Uptime Kuma monitors for addons that have none yet
  ha           High availability over several Proxmox hosts: discover | suggest | check | status | qdevice | test
  hetzner      Turn a Hetzner dedicated server into a Proxmox host, or order one: servers | setup | offers | order | orders | costs
  mcp          Let Claude look at the cluster (Model Context Protocol on stdin/stdout)  [--config <file>], reads only
  app-catalog  App catalog and bundles as JSON (no cluster needed)
  app          Homelab apps: list | install <name> | deploy --image/--compose | login <name> | remove <name>
  addon-outdated Installed vs. newest chart version of every addon as JSON
  cert-status  Certificate expiry (kubeadm + cluster TLS secrets) as JSON
  help         Show this help
  update       Update proxkube binary to latest release
  version      Print version

Update flags:
  --force          Download again even if already up to date`

// setValuesConfigPath tells the addon-values package which cluster config is in
// use (also when it is auto-detected), so overrides are found next to it.
func setValuesConfigPath(cfgPath string) {
	if cfgPath == "" {
		if detected, err := core.AutoDetect(); err == nil {
			cfgPath = detected
		}
	}
	values.SetConfigPath(cfgPath)
}
