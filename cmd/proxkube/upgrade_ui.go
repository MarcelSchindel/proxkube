package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type upgradeSubState int

const (
	upgLoading     upgradeSubState = iota
	upgPlan                        // show current state, enter target version
	upgConfirmSnap                 // ask whether to snapshot first
	upgSnapping                    // creating VM snapshots
	upgRunning                     // streaming kubeadm upgrade
	upgOutput                      // result panel
)

// ── model ─────────────────────────────────────────────────────────────────────

type upgradeUIModel struct {
	cfg           runtimeConfig
	sub           upgradeSubState
	width         int
	height        int
	spinFrame     int
	data          upgradeData
	targetVersion string // input being typed
	liveLines     []string
	outTitle      string
	outErr        error
	snapDone      bool
	backToMenu    bool
}

func newUpgradeUIModel(cfg runtimeConfig) upgradeUIModel {
	return upgradeUIModel{cfg: cfg, sub: upgLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type upgDataMsg struct {
	data upgradeData
	err  error
}

type upgLiveLineMsg string

type upgDoneMsg struct {
	title string
	err   error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m upgradeUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherUpgradeData(cfg)
		return upgDataMsg{data: data, err: err}
	}
}

func upgRunPipeline(cfg runtimeConfig, targetVersion string) tea.Cmd {
	return func() tea.Msg {
		var lines []string
		err := runUpgradePipeline(cfg, targetVersion, func(l string) {
			lines = append(lines, l)
		})
		title := "Upgrade Complete"
		if err != nil {
			title = "Upgrade Failed"
		}
		return upgDoneMsg{title: title, err: err}
	}
}

func upgSnapAllCmd(cfg runtimeConfig, snapName string) tea.Cmd {
	return func() tea.Msg {
		var lines []string
		err := createSnapshotAllVMs(cfg, snapName, "pre-upgrade snapshot", func(l string) {
			lines = append(lines, l)
		})
		title := "Snapshots Created"
		if err != nil {
			title = "Snapshot Failed"
		}
		return upgDoneMsg{title: title, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m upgradeUIModel) update(msg tea.Msg) (upgradeUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case upgDataMsg:
		m.data = msg.data
		if msg.err != nil {
			m.outTitle = "Load Error"
			m.outErr = msg.err
			m.sub = upgOutput
		} else {
			m.sub = upgPlan
			m.targetVersion = m.data.CurrentVersion
		}

	case upgDoneMsg:
		if m.sub == upgSnapping {
			// snapshot done → proceed to upgrade
			if msg.err != nil {
				m.outTitle = msg.title
				m.outErr = msg.err
				m.sub = upgOutput
			} else {
				m.snapDone = true
				m.sub = upgRunning
				m.liveLines = nil
				return m, upgRunPipeline(m.cfg, m.targetVersion)
			}
		} else {
			m.outTitle = msg.title
			m.outErr = msg.err
			m.sub = upgOutput
		}

	case tea.KeyMsg:
		switch m.sub {
		case upgPlan:
			return m.handlePlanKey(msg)
		case upgConfirmSnap:
			return m.handleConfirmSnapKey(msg)
		case upgRunning, upgSnapping:
			// no-op
		case upgOutput:
			switch msg.String() {
			case "ctrl+c", "q", "esc", "backspace", "enter":
				m.backToMenu = true
			}
		}
	}
	return m, nil
}

func (m upgradeUIModel) handlePlanKey(msg tea.KeyMsg) (upgradeUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "enter":
		if strings.TrimSpace(m.targetVersion) != "" {
			m.sub = upgConfirmSnap
		}
	case "tab":
		if m.data.LatestVersion != "" {
			m.targetVersion = m.data.LatestVersion
		}
	default:
		ch := msg.String()
		if len(ch) == 1 && (ch[0] >= '0' && ch[0] <= '9' || ch[0] == '.' || ch[0] == 'v' || ch[0] == '-') {
			m.targetVersion += ch
		} else if ch == "ctrl+h" || ch == "delete" {
			if len(m.targetVersion) > 0 {
				m.targetVersion = m.targetVersion[:len(m.targetVersion)-1]
			}
		}
	}
	return m, nil
}

func (m upgradeUIModel) handleConfirmSnapKey(msg tea.KeyMsg) (upgradeUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "backspace":
		m.sub = upgPlan
	case "y", "Y":
		// snapshot first
		snapName := safeSnapName("pre-upgrade")
		m.sub = upgSnapping
		m.liveLines = nil
		return m, upgSnapAllCmd(m.cfg, snapName)
	case "n", "N", "enter":
		// skip snapshot, run directly
		m.sub = upgRunning
		m.liveLines = nil
		return m, upgRunPipeline(m.cfg, m.targetVersion)
	}
	return m, nil
}

// ── styles ────────────────────────────────────────────────────────────────────

var (
	upgTitle  = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	upgDim    = lipgloss.NewStyle().Foreground(clrDim)
	upgMuted  = lipgloss.NewStyle().Foreground(clrMuted)
	upgAccent = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	upgGreen  = lipgloss.NewStyle().Foreground(clrGreen)
	upgAmber  = lipgloss.NewStyle().Foreground(clrAmber)
	upgRed    = lipgloss.NewStyle().Foreground(clrRed)
	upgInput  = lipgloss.NewStyle().Foreground(clrWhite).Bold(true).
			Background(tui.ColorPanelDim).Padding(0, 1)
)

// ── view ──────────────────────────────────────────────────────────────────────

func (m upgradeUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}

	title := upgTitle.Render("  ☸  Kubernetes Upgrade — " + m.cfg.ClusterName)
	border := upgDim.Render("  " + strings.Repeat("─", w-4))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case upgLoading:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+upgMuted.Render("Gathering cluster information…"))

	case upgPlan:
		lines = append(lines, m.viewPlan()...)

	case upgConfirmSnap:
		lines = append(lines, m.viewConfirmSnap()...)

	case upgSnapping:
		spin := lipgloss.NewStyle().Foreground(clrAmber).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+upgAmber.Render("Creating pre-upgrade VM snapshots…"))
		lines = append(lines, "")
		for _, l := range m.liveLines {
			lines = append(lines, "  "+upgMuted.Render(l))
		}

	case upgRunning:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+upgAccent.Render("Upgrading cluster to "+m.targetVersion+"…"))
		lines = append(lines, "")
		vis := m.height - 8
		if vis < 1 {
			vis = 1
		}
		start := 0
		if len(m.liveLines) > vis {
			start = len(m.liveLines) - vis
		}
		for _, l := range m.liveLines[start:] {
			lines = append(lines, "  "+upgMuted.Render(l))
		}

	case upgOutput:
		if m.outErr != nil {
			lines = append(lines, "  "+upgRed.Render("✗  "+m.outTitle))
			for _, wl := range wrapToWidth(m.outErr.Error(), w-4) {
				lines = append(lines, "  "+upgDim.Render(wl))
			}
		} else {
			lines = append(lines, "  "+upgGreen.Render("✓  "+m.outTitle))
		}
		lines = append(lines, "", "  "+upgDim.Render("Press esc or q to return to the menu."))
	}

	hint := ""
	switch m.sub {
	case upgPlan:
		hint = "type target version    enter proceed    esc back"
	case upgConfirmSnap:
		hint = "y snapshot first    n skip snapshot    esc back"
	}
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+upgDim.Render(hint))
	}

	return strings.Join(lines, "\n")
}

func (m upgradeUIModel) viewPlan() []string {
	var lines []string

	// ── Upgrade Advisor ────────────────────────────────────────────────────────
	cur := m.data.CurrentVersion
	latest := m.data.LatestVersion
	if latest != "" {
		advisorStyle := upgGreen
		advisorMsg := "✓  Cluster is up to date (" + cur + ")"
		if latest != "" && cur != "" && cur != latest {
			advisorStyle = upgAmber
			advisorMsg = "↑  Update available: " + cur + " → " + latest
		}
		lines = append(lines,
			"  "+upgAccent.Render("UPGRADE ADVISOR"),
			"",
			"  "+advisorStyle.Render(advisorMsg),
			"  "+upgDim.Render("Latest stable: "+latest+"   ·   dl.k8s.io/release/stable.txt"),
			"",
		)
	}

	lines = append(lines,
		"  "+upgAccent.Render("CLUSTER NODES"),
		"",
	)
	for _, n := range m.data.Nodes {
		roleStr := upgDim.Render(fmt.Sprintf("%-14s", n.Role))
		verStr := upgMuted.Render(n.Version)
		lines = append(lines, fmt.Sprintf("  %s  %-30s  %s", roleStr, upgMuted.Render(n.Name), verStr))
	}

	lines = append(lines, "", "  "+upgAccent.Render("TARGET VERSION"), "")
	lines = append(lines,
		"  "+upgMuted.Render("Enter the Kubernetes version to upgrade to:"),
		"  "+upgInput.Render(m.targetVersion+"_"),
		"",
		"  "+upgDim.Render("Example: v1.31.0    ⚠  Max one minor version per upgrade (1.29 → 1.30)"),
	)
	if latest != "" {
		lines = append(lines, "  "+upgDim.Render("Press tab to use latest: "+latest))
	}
	return lines
}

func (m upgradeUIModel) viewConfirmSnap() []string {
	return []string{
		"  " + upgAccent.Render("Ready to upgrade:"),
		"",
		"  " + upgMuted.Render(fmt.Sprintf("Current:  %s", m.data.CurrentVersion)),
		"  " + upgMuted.Render(fmt.Sprintf("Target:   %s", m.targetVersion)),
		"",
		"  " + upgAmber.Render("Recommendation: create VM snapshots before upgrading."),
		"  " + upgDim.Render("This lets you roll back all nodes if the upgrade fails."),
		"",
		"  " + upgAccent.Render("Create pre-upgrade snapshots of all VMs?"),
		"",
		"  " + upgDim.Render("[y] Yes — snapshot first (recommended)"),
		"  " + upgDim.Render("[n] No  — start upgrade immediately"),
		"  " + upgDim.Render("[esc] Cancel"),
	}
}
