package main

// menu_ui.go is the "spine" of the top-level proxkube menu TUI: state
// enum, menu-entry catalog, two-level navigation structures, message
// types, the menuModel struct and its constructor.  The rest of the
// model lives in sibling files:
//
//   menu_ui_update.go  — Init / Update, per-state key handlers, all
//                        start*() dispatchers, runCaptured helper
//   menu_ui_views.go   — styles, View dispatcher + viewMenu / viewRunning /
//                        viewOutput renderers, runMainMenu entry point
//
// This keeps each file well under ~1000 LoC and cleanly separates state
// transitions from rendering.

import (
	"time"
)

// ─── states ───────────────────────────────────────────────────────────────────

type menuState int

const (
	stateMenu             menuState = iota
	stateRunning                    // command executing, spinner shown
	stateOutput                     // scrollable result panel
	stateAddon                      // interactive addon manager
	stateConfig                     // interactive .env editor
	stateLog                        // interactive log viewer
	stateHomeLab                    // homelab one-shot installer
	stateDestroy                    // destroy cluster TUI
	stateHealth                     // dedicated health view
	stateStatus                     // dedicated cluster status view
	stateList                       // dedicated cluster list view
	stateSecrets                    // dedicated secrets view
	stateGitops                     // GitOps status / setup / enforce
	stateCost                       // Proxmox resource usage
	stateEtcdSnap                   // etcd snapshot management
	stateVMSnap                     // VM snapshot management
	stateUpgrade                    // K8s upgrade pipeline
	stateScale                      // node scaling (add/remove workers)
	stateIngress                    // ingress / TLS cert overview
	statePodHealth                  // pod health dashboard
	statePodLogs                    // live pod log streamer
	statePVC                        // PVC overview
	stateDiagram                    // cluster diagram / topology view
	stateSecurity                   // Security Overview (baseline + live checks)
	stateDoctor                     // Pre-flight doctor (Proxmox + network readiness)
	stateCertRot                    // Cert rotation (kubeadm certs renew all)
	stateBackupSched                // Backup schedule (etcd + VM snapshots via cron)
	stateUpgradePreflight           // Upgrade preflight (deprecated APIs, node/kubelet skew)
	stateNautikQR                   // Nautik deeplink QR code
	stateOSUpgrade                  // Rolling OS upgrade (drain → snapshot → apt → reboot)
	stateVMResize                   // VM Resize (CPU / RAM without replace)
	stateClusterMigrate             // Cluster Migrate (export etcd + restore to new cluster)
	stateOIDC                       // OIDC Integration (Authentik as kube-apiserver OIDC provider)
)

// ─── menu entries ─────────────────────────────────────────────────────────────

type menuEntry struct {
	label    string
	action   string
	desc     string
	needsCfg bool
	isSep    bool
	catLabel string // category name shown in separator header; "" = plain divider line
	inline   bool   // true → run inside TUI; false → exit TUI and hand off to main
}

var allMenuEntries = []menuEntry{
	{isSep: true, catLabel: "Cluster Management", desc: "Install, rebuild, scale and upgrade clusters"},
	{label: "Install Cluster", action: "install", desc: "Create a new Kubernetes cluster on Proxmox", needsCfg: true, inline: false},
	{label: "Reinstall Cluster", action: "reinstall", desc: "Tear down and recreate the cluster from scratch", needsCfg: true, inline: false},
	{label: "Scale Nodes", action: "scale", desc: "Add or remove worker nodes", needsCfg: true, inline: true},
	{label: "Rolling OS Upgrade", action: "os-upgrade", desc: "Drain → snapshot → apt dist-upgrade → reboot, node-by-node", needsCfg: true, inline: true},
	{label: "VM Resize", action: "vm-resize", desc: "Change CPU / RAM for any cluster VM without replacing it", needsCfg: true, inline: true},
	{label: "Upgrade Kubernetes", action: "upgrade", desc: "Guided kubeadm upgrade pipeline", needsCfg: true, inline: true},
	{label: "Upgrade Preflight", action: "upgrade-preflight", desc: "Scan for deprecated APIs, node readiness, kubelet skew", needsCfg: true, inline: true},
	{label: "Destroy Cluster", action: "destroy", desc: "Permanently delete all VMs and configuration", needsCfg: true, inline: true},
	{label: "HomeLab Installer", action: "homelab", desc: "Install a curated HomeLab stack in one shot", needsCfg: true, inline: true},
	{label: "Pre-flight Doctor", action: "doctor", desc: "Check Proxmox, template, storage, VMID/IP collisions, DNS", needsCfg: true, inline: true},
	{isSep: true, catLabel: "Monitoring", desc: "Inspect cluster state, health and resource usage"},
	{label: "Cluster Diagram", action: "diagram", desc: "Visual topology — nodes, namespaces, ingresses, PVCs", needsCfg: true, inline: true},
	{label: "Cluster Status", action: "status", desc: "Show nodes and running workloads", needsCfg: true, inline: true},
	{label: "Cluster Health", action: "health", desc: "Run health checks", needsCfg: true, inline: true},
	{label: "Cluster Cost", action: "cost", desc: "Proxmox CPU / memory / disk usage per VM", needsCfg: true, inline: true},
	{label: "Pod Health", action: "pod-health", desc: "CrashLoop / Pending / OOMKilled pods, restart actions", needsCfg: true, inline: true},
	{label: "Pod Logs", action: "pod-logs", desc: "Live log streamer — namespace › pod › container", needsCfg: true, inline: true},
	{label: "Addon Logs", action: "logs", desc: "Show recent logs for an installed addon", needsCfg: true, inline: true},
	{label: "Ingress Overview", action: "ingress", desc: "Ingress rules with TLS cert expiry", needsCfg: true, inline: true},
	{label: "PVC Overview", action: "pvc", desc: "PersistentVolumeClaims — capacity, class, status", needsCfg: true, inline: true},
	{label: "Secrets", action: "secrets", desc: "Show addon credentials, URLs and tokens", needsCfg: true, inline: true},
	{label: "Import to Nautik", action: "nautik-qr", desc: "QR code deeplink to import the cluster into Nautik (iOS / macOS)", needsCfg: true, inline: true},
	{label: "List Clusters", action: "list", desc: "Show all known clusters", needsCfg: true, inline: true},
	{isSep: true, catLabel: "Maintenance", desc: "Backups, snapshots and recovery"},
	{label: "VM Snapshots", action: "vm-snap", desc: "Create, rollback or delete Proxmox VM snapshots", needsCfg: true, inline: true},
	{label: "etcd Snapshots", action: "etcd-snap", desc: "Backup and manage etcd cluster state", needsCfg: true, inline: true},
	{label: "Cert Rotation", action: "cert-rotate", desc: "Renew kubeadm certificates on all control planes", needsCfg: true, inline: true},
	{label: "Backup Scheduler", action: "backup-schedule", desc: "Schedule etcd + VM snapshots via cron with retention", needsCfg: true, inline: true},
	{label: "Cluster Migrate", action: "cluster-migrate", desc: "Export etcd snapshot locally and restore to a new cluster", needsCfg: true, inline: true},
	{isSep: true, catLabel: "Security", desc: "Baseline, hardening checks and post-install posture"},
	{label: "Security Overview", action: "security", desc: "PSA, TLS, Kyverno, Falco, backups — see SECURITY.md", needsCfg: true, inline: true},
	{label: "OIDC Integration", action: "oidc", desc: "Configure Authentik as kube-apiserver OIDC provider", needsCfg: true, inline: true},
	{isSep: true, catLabel: "Applications", desc: "Manage Kubernetes addons and applications"},
	{label: "Addon Manager", action: "addon", desc: "Install, upgrade and remove addons interactively", needsCfg: true, inline: true},
	{isSep: true, catLabel: "GitOps", desc: "Manage cluster state via Git — Gitea + ArgoCD"},
	{label: "GitOps Status", action: "gitops-status", desc: "ArgoCD sync/health — managed vs bootstrap vs unmanaged", needsCfg: true, inline: true},
	{label: "GitOps Setup", action: "gitops-setup", desc: "Bootstrap Gitea repo + ArgoCD app-of-apps", needsCfg: true, inline: true},
	{label: "Enforce Mode", action: "gitops-enforce", desc: "Toggle GITOPS_ENFORCE (block direct addon mutations)", needsCfg: true, inline: true},
	{isSep: true, catLabel: "Settings", desc: "Edit configuration and environment variables"},
	{label: "Config Editor", action: "config", desc: "Edit .env settings – creates one from the example if missing", needsCfg: false, inline: true},
	{isSep: true, catLabel: ""},
	{label: "Exit", action: "exit", desc: "Quit proxkube", needsCfg: false, inline: false},
}

func selectableMenuEntries() []menuEntry {
	out := make([]menuEntry, 0, len(allMenuEntries))
	for _, e := range allMenuEntries {
		if !e.isSep {
			out = append(out, e)
		}
	}
	return out
}

// ─── two-level navigation ─────────────────────────────────────────────────────

type menuNavLevel int

const (
	menuNavTop menuNavLevel = iota
	menuNavSub
)

type menuCategory struct {
	label   string
	desc    string
	entries []menuEntry
}

func buildMenuCategories() []menuCategory {
	var cats []menuCategory
	var cur menuCategory
	inCat := false
	for _, e := range allMenuEntries {
		if e.isSep {
			if inCat && len(cur.entries) > 0 {
				cats = append(cats, cur)
			}
			if e.catLabel != "" {
				cur = menuCategory{label: e.catLabel, desc: e.desc}
				inCat = true
			} else {
				inCat = false
			}
			continue
		}
		if inCat {
			cur.entries = append(cur.entries, e)
		} else {
			// standalone entries (Exit) stored as label-less categories
			cats = append(cats, menuCategory{entries: []menuEntry{e}})
		}
	}
	if inCat && len(cur.entries) > 0 {
		cats = append(cats, cur)
	}
	return cats
}

// ─── messages ─────────────────────────────────────────────────────────────────

type menuTickMsg time.Time

type outputResultMsg struct {
	title string
	lines []string
	err   error
}

// ─── model ────────────────────────────────────────────────────────────────────

type menuModel struct {
	cfg       runtimeConfig
	cfgPath   string
	cfgLoaded bool

	selectable []menuEntry

	// two-level navigation
	navLevel  menuNavLevel
	catCursor int
	subCursor int
	activeCat int

	width      int
	height     int
	logoReveal int
	spinFrame  int

	state menuState

	// stateRunning
	runningLabel string

	// stateOutput
	outTitle  string
	outLines  []string
	outScroll int
	outErr    error

	selected string // non-inline action to hand back to main; "" = nothing

	// stateAddon
	addon addonUIModel

	// stateConfig
	cfgEditor configUIModel

	// stateLog
	logsUI logsUIModel

	// stateHomeLab
	homelab homelabUIModel

	// stateDestroy
	destroyUI destroyUIModel

	// stateHealth
	healthUI healthUIModel

	// stateStatus
	statusUI statusUIModel

	// stateList
	listUI listUIModel

	// stateSecrets
	secretsUI secretsUIModel

	// stateGitops
	gitopsUI gitopsUIModel

	// stateCost
	costUI costUIModel

	// stateEtcdSnap
	etcdSnapUI etcdSnapUIModel

	// stateVMSnap
	vmSnapUI vmSnapUIModel

	// stateUpgrade
	upgradeUI upgradeUIModel

	// stateScale
	scaleUI scaleUIModel

	// stateIngress
	ingressUI ingressUIModel

	// statePodHealth
	podHealthUI podHealthUIModel

	// statePodLogs
	podLogsUI podLogsUIModel

	// statePVC
	pvcUI pvcUIModel

	// stateDiagram
	diagramUI clusterDiagramUIModel

	// stateSecurity
	securityUI securityUIModel

	// stateDoctor
	doctorUI doctorUIModel

	// stateCertRot
	certRotUI certRotUIModel

	// stateBackupSched
	backupSchedUI backupSchedUIModel

	// stateUpgradePreflight
	upgPreUI upgPreflightUIModel

	// stateNautikQR
	nautikQRUI nautikQRUIModel

	// stateOSUpgrade
	osUpgradeUI osUpgradeUIModel

	// stateVMResize
	vmResizeUI vmResizeUIModel

	// stateClusterMigrate
	clusterMigrateUI clusterMigrateUIModel

	// stateOIDC
	oidcUI oidcUIModel
}

func newMenuModel(cfg runtimeConfig, cfgPath string, cfgLoaded bool) menuModel {
	m := menuModel{
		cfg:        cfg,
		cfgPath:    cfgPath,
		cfgLoaded:  cfgLoaded,
		selectable: selectableMenuEntries(),
	}
	if !cfgLoaded {
		// without a config only Settings (Config Editor) is useful – start there
		for i, c := range buildMenuCategories() {
			if c.label == "Settings" {
				m.catCursor = i
			}
		}
	}
	return m
}
