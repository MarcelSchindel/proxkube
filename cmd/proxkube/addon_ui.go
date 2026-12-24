package main

import (
	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ─── sub-states ───────────────────────────────────────────────────────────────

type addonSubState int

const (
	addonSubLoading addonSubState = iota
	addonSubList
	addonSubActions  // action picker for selected addon
	addonSubDepCheck // dependency check before install
	addonSubConfirm  // danger-confirm dialog
	addonSubRunning  // executing install/upgrade/remove
	addonSubOutput   // scrollable result panel
)

// ─── messages ─────────────────────────────────────────────────────────────────

type addonListResultMsg struct {
	rows []addonRow
	err  error
}

type addonOpResultMsg struct {
	title string
	lines []string
	err   error
}

// addonLiveLineMsg carries a single line of output while an operation is running.
type addonLiveLineMsg string

// addonStreamDoneMsg signals the end of a streaming operation.
type addonStreamDoneMsg struct {
	title string
	lines []string
	err   error
}

// addonVersionsMsg carries the result of the async latest-version fetch.
type addonVersionsMsg struct {
	versions map[string]string // addon name → latest version
}

// ─── sub-model ────────────────────────────────────────────────────────────────

type addonUIModel struct {
	cfg     runtimeConfig
	cfgPath string
	sub     addonSubState
	width   int
	height  int

	// list
	rows             []addonRow
	cursor           int
	scroll           int
	loadErr          error
	checkingVersions bool

	// action submenu
	selectedIdx  int
	actionItems  []string
	actionCursor int

	// dependency check
	depHard   []depViolation
	depWarn   []depViolation
	depCursor int // 0=install-anyway 1=back (only shown when no hard deps)

	// danger confirm
	confirmCursor int // 0=yes 1=cancel

	// running
	runTitle     string
	spinFrame    int
	liveLines    []string // lines received while in addonSubRunning
	streamReader tea.Cmd  // called repeatedly to read next line from pipe

	// output
	outTitle  string
	outLines  []string
	outScroll int
	outErr    error

	backToMenu bool // signal to parent to switch back to main menu
}

func newAddonUIModel(cfg runtimeConfig, cfgPath string) addonUIModel {
	return addonUIModel{cfg: cfg, cfgPath: cfgPath, sub: addonSubLoading}
}

// ─── styles ───────────────────────────────────────────────────────────────────

var (
	amHdrStyle     = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	amBorderStyle  = lipgloss.NewStyle().Foreground(tui.ColorBorder)
	amDimStyle     = lipgloss.NewStyle().Foreground(tui.ColorDisabled)
	amItemStyle    = lipgloss.NewStyle().Foreground(tui.ColorTextSoft)
	amInstalledSt  = lipgloss.NewStyle().Foreground(tui.ColorSuccess)
	amNotInstSt    = lipgloss.NewStyle().Foreground(tui.ColorDim)
	amChartStyle   = lipgloss.NewStyle().Foreground(tui.ColorAccentDeep)
	amNsStyle      = lipgloss.NewStyle().Foreground(tui.ColorDim)
	amHintStyle    = lipgloss.NewStyle().Foreground(tui.ColorHint)
	amScrollStyle  = lipgloss.NewStyle().Foreground(tui.ColorDim)
	amErrStyle     = lipgloss.NewStyle().Foreground(tui.ColorDanger)
	amWarnStyle    = lipgloss.NewStyle().Foreground(tui.ColorWarn)
	amGoodStyle    = lipgloss.NewStyle().Foreground(tui.ColorSuccess).Bold(true)
	amActionCursor = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	amActionItem   = lipgloss.NewStyle().Foreground(tui.ColorText)
	amDangerStyle  = lipgloss.NewStyle().Foreground(tui.ColorDanger)
	amSpinnerStyle = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	amOutLineStyle = lipgloss.NewStyle().Foreground(tui.ColorText)

	amHelmStyle     = lipgloss.NewStyle().Foreground(tui.ColorAccentDim)
	amManifestStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#94a3b8"))

	amInstalledIcon = lipgloss.NewStyle().Foreground(tui.ColorSuccess).Render("✅")
	amNotInstIcon   = lipgloss.NewStyle().Foreground(tui.ColorDisabled).Render("○ ")
)

// addonInstallType returns "helm", "manifest", or "" based on the Chart field.
func addonInstallType(row addonRow) string {
	switch {
	case row.Status != "installed":
		return ""
	case row.Chart == "(manifest)":
		return "manifest"
	case row.Chart != "":
		return "helm"
	default:
		return "manifest" // installed but no chart info → manifest
	}
}
