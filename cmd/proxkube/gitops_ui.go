package main

// gitops_ui.go is the spine of the GitOps TUI: imports, the sub-view enum,
// bootstrap addon set, all msg types, and the gitopsUIModel struct + its
// constructor.  The rest of the model lives in:
//
//   gitops_ui_cmds.go    — async tea.Cmd factories (status / setup stream /
//                          enforce / sync / history / rollback / values)
//   gitops_ui_update.go  — update() dispatcher and per-sub-view key handlers
//   gitops_ui_views.go   — view() + viewStatus/Setup/Enforce/History/Values
//                          plus buildStatusLines / colorizeSetupLine helpers
//
// Same shape as homelab_ui / menu_ui — spine + cmds + update + views.

import (
	tea "github.com/charmbracelet/bubbletea"
)

// ── sub-view enum ─────────────────────────────────────────────────────────────

type gitopsSubView int

const (
	gitopsViewStatus gitopsSubView = iota
	gitopsViewSetup
	gitopsViewEnforce
	gitopsViewHistory // sync history + rollback for a single app
	gitopsViewValues  // Helm values editor for a single addon
)

// ── data types ────────────────────────────────────────────────────────────────

type gitopsStatusRow struct {
	name       string
	argoSync   string
	argoHealth string
	category   string // "bootstrap" | "managed" | "unmanaged"
}

// ── messages ──────────────────────────────────────────────────────────────────

type gitopsStatusLoadedMsg struct {
	rows []gitopsStatusRow
	err  error
}

type gitopsLineMsg string

type gitopsDoneMsg struct {
	err error
}

type gitopsEnforcePrereqMsg struct {
	ok  bool
	err string
}

type gitopsEnforceSavedMsg struct {
	err error
}

// sync trigger messages
type gitopsSyncRowDoneMsg struct {
	appName string
	err     error
}

type gitopsSyncAllDoneMsg struct {
	count int
	err   error
}

// history messages
type gitopsHistoryLoadedMsg struct {
	addon string
	rows  []argoHistory
	err   error
}

type gitopsRollbackDoneMsg struct {
	err error
}

// values editor messages
type gitopsValuesFetchedMsg struct {
	addon   string
	content string
	sha     string
	err     error
}

type gitopsEditorReturnMsg struct {
	newContent string
	sha        string
}

type gitopsValuesSavedMsg struct {
	err error
}

// ── model ─────────────────────────────────────────────────────────────────────

type gitopsUIModel struct {
	cfg        runtimeConfig
	cfgPath    string
	sub        gitopsSubView
	width      int
	height     int
	spinFrame  int
	backToMenu bool

	// status sub-view
	statusLoading bool
	statusRows    []gitopsStatusRow
	statusErr     error
	statusScroll  int
	statusCursor  int               // index into statusRows
	statusMsg     string            // transient status bar message
	syncingApp    string            // name of app currently being synced
	syncDoneApps  map[string]string // appName → "" (ok) or error string

	// setup sub-view
	setupLines   []string
	setupDone    bool
	setupErr     error
	setupScroll  int
	streamReader tea.Cmd

	// enforce sub-view
	enforceLoading   bool
	enforcePrereqOK  bool
	enforcePrereqErr string
	enforceCursor    int
	enforceSaving    bool
	enforceDone      bool
	enforceResult    string

	// history sub-view
	historyAddon    string
	historyLoading  bool
	historyRows     []argoHistory
	historyErr      error
	historyCursor   int
	historyRolling  bool
	historyRollDone bool
	historyRollErr  error

	// values editor sub-view
	valuesAddon    string
	valuesLoading  bool
	valuesContent  string
	valuesGiteaSHA string
	valuesErr      error
	valuesTempPath string
	valuesSaving   bool
	valuesDone     bool
	valuesResult   string
}

func newGitopsUIModel(cfg runtimeConfig, cfgPath string, sub gitopsSubView) gitopsUIModel {
	return gitopsUIModel{
		cfg:          cfg,
		cfgPath:      cfgPath,
		sub:          sub,
		syncDoneApps: map[string]string{},
	}
}

// ── commands ──────────────────────────────────────────────────────────────────
