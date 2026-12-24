package main

// homelab_ui.go is the "spine" of the HomeLab TUI: imports, addon stack
// definition, enums, message types, the homelabUIModel struct and its
// constructor.  The rest of the model is split across three files:
//
//   homelab_ui_cmds.go    — async tea.Cmd factories (install streaming,
//                           cluster streaming, CSR approval, preflight)
//   homelab_ui_update.go  — update() dispatcher, per-state key handlers,
//                           small pure helpers (addonEmoji, planVisLines…)
//   homelab_ui_views.go   — view() dispatcher and every view*() renderer
//
// This split keeps each file well under ~1200 LoC and puts concerns of
// similar kind together: state machine vs. async work vs. rendering.

import (
	tea "github.com/charmbracelet/bubbletea"
)

// addonEnvKey returns the config env key that controls whether an addon is
// enabled (e.g. "metallb" → "ADDON_METALLB"). Returns "" if no env key exists.
func addonEnvKey(name string) string {
	if d := addonByName(name); d != nil {
		return d.EnvKey
	}
	return ""
}

// ─── network mode ─────────────────────────────────────────────────────────────

type hlNetMode int

const (
	hlModeNodePort hlNetMode = iota // Traefik NodePort — no MetalLB (Hetzner/single-IP setups)
	hlModeLB                        // MetalLB + Traefik LoadBalancer (bare-metal with IP pool)
)

// ─── sub-states ───────────────────────────────────────────────────────────────

type hlSubState int

const (
	hlSubCheck           hlSubState = iota // querying cluster state
	hlSubMode                              // pick network mode (NodePort vs MetalLB)
	hlSubPlan                              // confirm / toggle addons
	hlSubExposure                          // pick per-addon exposure mode (public vs tailnet)
	hlSubPreflightRun                      // running API token checks (spinner)
	hlSubPreflightResult                   // showing preflight results, user decides
	hlSubClusterInstall                    // streaming cluster bootstrap (VMs + K8s)
	hlSubRunning                           // streaming addon installs sequentially
	hlSubSummary                           // all done
	hlSubOIDCPrompt                        // offer OIDC setup when Authentik was installed
	hlSubOIDCRun                           // embedded OIDC flow
)

// ─── messages ─────────────────────────────────────────────────────────────────

type hlCheckMsg struct {
	rows          []addonRow
	clusterExists bool
	err           error
}

// hlPreflightMsg carries the results of the API token preflight check.
type hlPreflightMsg struct {
	results []pfResult
}

// hlLineMsg carries one live output line while an addon is being installed.
type hlLineMsg string

// hlDoneMsg signals that the current addon install finished (success or error).
type hlDoneMsg struct {
	lines []string
	err   error
}

// hlCSRApproveMsg is sent after approveKubeletCSRs completes pre-addon-install.
type hlCSRApproveMsg struct {
	count int
	names []string
}

// hlSecretsDoneMsg is sent after the auto-persist-secrets-to-Vault step at the
// end of the homelab installer. Carries the error (or nil) from runSecrets.
type hlSecretsDoneMsg struct{ err error }

// ─── plan item ────────────────────────────────────────────────────────────────

type hlItem struct {
	name      string
	installed bool // already in cluster — will be skipped
	selected  bool // user wants to install (defaults to true when not installed)

	// set after install attempt
	done   bool
	failed bool
	err    error
}

// hlClusterStep tracks one phase of the cluster bootstrap (VMs + Kubernetes).
type hlClusterStep struct {
	name   string
	emoji  string
	done   bool
	failed bool
}

// ─── model ────────────────────────────────────────────────────────────────────

type homelabUIModel struct {
	cfg        runtimeConfig
	cfgPath    string
	width      int
	height     int
	spinFrame  int
	backToMenu bool

	sub       hlSubState
	netMode   hlNetMode  // chosen in hlSubMode, affects metallb + traefik
	modeCur   int        // cursor in mode picker (0=NodePort, 1=MetalLB)
	checkRows []addonRow // saved from hlCheckMsg so we can build plan after mode pick

	// cluster phase
	clusterExists        bool // false → bootstrap VMs+K8s before addons
	clusterInstallDone   bool
	clusterInstallFailed bool
	clusterInstallErr    error

	items  []hlItem
	cursor int // plan-list cursor
	scroll int // plan-list scroll offset

	// log file path written in parallel during install (set in startInstall)
	logPath string

	// cluster phase list (parsed from [N/M] output lines)
	clusterSteps []hlClusterStep
	clusterTotal int
	clusterCur   int

	// running state
	currentIdx     int      // index in h.items currently being installed
	installSeq     int      // 1-based count of installs (for "X of N" display)
	totalToInstall int      // total selected-and-not-installed
	liveLines      []string // streaming output lines for current addon
	streamReader   tea.Cmd  // re-issued on every hlLineMsg (command-chain pattern)

	// preflight
	pfResults []pfResult
	pfCursor  int // 0 = proceed, 1 = back (in result screen)

	// exposure picker
	exposureAddons []string                 // addons shown in picker (subset of exposableAddons that are selected)
	exposureMap    map[string]addonExposure // addon → chosen mode
	exposureCur    int                      // cursor in exposure list

	// summary scroll
	sumScroll int

	// secrets persistence — runs once when entering hlSubSummary
	secretsTriggered bool
	secretsDone      bool
	secretsErr       error

	// embedded OIDC flow (hlSubOIDCRun)
	oidcUI oidcUIModel

	// events panel scroll (cluster install + addon running views)
	// negative = pinned to tail; ≥0 = absolute line index of top visible line
	evScroll int
	evPinned bool // true = auto-scroll to newest line
}

func newHomelabUIModel(cfg runtimeConfig, cfgPath string) homelabUIModel {
	return homelabUIModel{cfg: cfg, cfgPath: cfgPath, sub: hlSubCheck, evPinned: true}
}
