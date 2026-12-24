package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	menuview "github.com/MarcelSchindel/proxkube/internal/views/menu"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ─── styles ───────────────────────────────────────────────────────────────────

var (
	menuCursorLblStyle = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	menuItemLblStyle   = lipgloss.NewStyle().Foreground(tui.ColorTextSoft)

	outHeaderStyle = lipgloss.NewStyle().
			Foreground(tui.ColorAccent).
			Bold(true)
	outBorderStyle = lipgloss.NewStyle().
			Foreground(tui.ColorBorder)
	outLineStyle = lipgloss.NewStyle().
			Foreground(tui.ColorText)
	outErrStyle = lipgloss.NewStyle().
			Foreground(tui.ColorDanger)
	outScrollStyle = lipgloss.NewStyle().
			Foreground(tui.ColorDim)
	outHintStyle = lipgloss.NewStyle().
			Foreground(tui.ColorHint)
)

// ─── view ─────────────────────────────────────────────────────────────────────

func (m menuModel) View() string {
	switch m.state {
	case stateRunning:
		return m.viewRunning()
	case stateOutput:
		return m.viewOutput()
	case stateAddon:
		return m.addon.view()
	case stateConfig:
		return m.cfgEditor.view()
	case stateLog:
		return m.logsUI.view()
	case stateHomeLab:
		return m.homelab.view()
	case stateDestroy:
		return m.destroyUI.view()
	case stateHealth:
		return m.healthUI.view()
	case stateStatus:
		return m.statusUI.view()
	case stateList:
		return m.listUI.view()
	case stateSecrets:
		return m.secretsUI.view()
	case stateGitops:
		return m.gitopsUI.view()
	case stateCost:
		return m.costUI.view()
	case stateEtcdSnap:
		return m.etcdSnapUI.view()
	case stateVMSnap:
		return m.vmSnapUI.view()
	case stateUpgrade:
		return m.upgradeUI.view()
	case stateScale:
		return m.scaleUI.view()
	case stateIngress:
		return m.ingressUI.view()
	case statePodHealth:
		return m.podHealthUI.view()
	case statePodLogs:
		return m.podLogsUI.view()
	case statePVC:
		return m.pvcUI.view()
	case stateDiagram:
		return m.diagramUI.view()
	case stateSecurity:
		return m.securityUI.view()
	case stateDoctor:
		return m.doctorUI.view()
	case stateCertRot:
		return m.certRotUI.view()
	case stateBackupSched:
		return m.backupSchedUI.view()
	case stateUpgradePreflight:
		return m.upgPreUI.view()
	case stateNautikQR:
		return m.nautikQRUI.view()
	case stateOSUpgrade:
		return m.osUpgradeUI.view()
	case stateVMResize:
		return m.vmResizeUI.view()
	case stateClusterMigrate:
		return m.clusterMigrateUI.view()
	case stateOIDC:
		return m.oidcUI.view()
	default:
		return m.viewMenu()
	}
}

// viewMenu renders the main logo + two-level navigation menu via menuview.
func (m menuModel) viewMenu() string {
	cats := buildMenuCategories()
	viewCats := make([]menuview.Category, len(cats))
	for i, c := range cats {
		entries := make([]menuview.Entry, len(c.entries))
		for j, e := range c.entries {
			entries[j] = menuview.Entry{
				Label:    e.label,
				Desc:     e.desc,
				Action:   e.action,
				NeedsCfg: e.needsCfg,
				Danger:   e.action == "destroy",
			}
		}
		viewCats[i] = menuview.Category{
			Label:   c.label,
			Desc:    c.desc,
			Entries: entries,
		}
	}

	level := menuview.LevelTop
	if m.navLevel == menuNavSub {
		level = menuview.LevelSub
	}

	vm := menuview.Model{
		Categories: viewCats,
		Level:      level,
		CatCursor:  m.catCursor,
		SubCursor:  m.subCursor,
		ActiveCat:  m.activeCat,
		Tick:       m.spinFrame,
		CfgPath:    m.cfgPath,
		CfgLoaded:  m.cfgLoaded,
	}
	vm.SetSize(m.width, m.height)
	return vm.View()
}

// viewRunning renders a centered spinner while a command is executing.
func (m menuModel) viewRunning() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	h := m.height
	if h < 10 {
		h = 10
	}

	center := func(s string) string {
		pad := (w - visW(s)) / 2
		if pad < 0 {
			pad = 0
		}
		return strings.Repeat(" ", pad) + s
	}

	frame := spinnerFrames[m.spinFrame%len(spinnerFrames)]
	spinner := lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true).Render(frame)
	label := lipgloss.NewStyle().Foreground(tui.ColorTextSoft).Render("  " + m.runningLabel + "…")

	rows := make([]string, 0, len(proxkubeLogoLines)+4)
	// small logo (static, fully revealed)
	for i, line := range proxkubeLogoLines {
		clr := celebrationPalette[(i+m.spinFrame/4)%len(celebrationPalette)]
		rows = append(rows, center(lipgloss.NewStyle().Foreground(clr).Bold(true).Render(line)))
	}
	rows = append(rows, "")
	rows = append(rows, center(spinner+label))
	rows = append(rows, "")
	rows = append(rows, center(lipgloss.NewStyle().Foreground(tui.ColorDisabled).Render("ctrl+c to abort")))

	topPad := (h - len(rows)) / 2
	if topPad < 1 {
		topPad = 1
	}
	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}
	sb.WriteString(strings.Join(rows, "\n"))
	return sb.String()
}

// viewOutput renders the captured command output in a scrollable panel.
func (m menuModel) viewOutput() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	h := m.height
	if h < 10 {
		h = 10
	}

	inner := w - 4 // 2 chars margin each side
	vis := m.outputVisLines()
	total := len(m.outLines)
	scroll := m.outScroll

	// clamp scroll
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
	}

	// ── header ───────────────────────────────────────────────────────────────
	scrollInfo := fmt.Sprintf("[%d/%d]", scroll+1, total)
	titleText := outHeaderStyle.Render(m.outTitle)
	infoText := outScrollStyle.Render(scrollInfo)
	gap := inner - visW(titleText) - visW(infoText) - 2
	if gap < 1 {
		gap = 1
	}
	header := "  " + titleText + strings.Repeat(" ", gap) + infoText
	divider := outBorderStyle.Render("  " + strings.Repeat("─", inner))

	// ── content lines ────────────────────────────────────────────────────────
	end := scroll + vis
	if end > total {
		end = total
	}
	visibleLines := m.outLines[scroll:end]

	// error badge if the command returned an error
	var errBadge string
	if m.outErr != nil {
		errBadge = "\n  " + outErrStyle.Render("error: "+m.outErr.Error())
	}

	// ── footer ───────────────────────────────────────────────────────────────
	hint := outHintStyle.Render("esc / q  back    ↑↓ / j k  scroll    g G  top/bottom    PgUp PgDn  page")

	// ── assemble ─────────────────────────────────────────────────────────────
	var sb strings.Builder

	// top padding so the panel sits roughly in the middle
	contentRows := 3 + vis + 2 // header + divider + blank + vis lines + blank + footer
	topPad := (h - contentRows) / 2
	if topPad < 1 {
		topPad = 1
	}
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}

	sb.WriteString(header + "\n")
	sb.WriteString(divider + "\n")
	sb.WriteByte('\n')

	for _, line := range visibleLines {
		// strip trailing \r if present
		line = strings.TrimRight(line, "\r")
		sb.WriteString("  " + outLineStyle.Render(line) + "\n")
	}

	// fill empty lines so footer doesn't jump when content is short
	for i := len(visibleLines); i < vis; i++ {
		sb.WriteByte('\n')
	}

	if errBadge != "" {
		sb.WriteString(errBadge + "\n")
	} else {
		sb.WriteByte('\n')
	}
	sb.WriteString("  " + hint + "\n")

	return sb.String()
}

// ─── entry point ─────────────────────────────────────────────────────────────

// runMainMenu launches the interactive TUI menu and returns the chosen action.
// "exit" or "" means the user quit without selecting a non-inline operation.
func runMainMenu(cfg runtimeConfig, cfgPath string, cfgLoaded bool) (string, error) {
	m := newMenuModel(cfg, cfgPath, cfgLoaded)
	p := tea.NewProgram(m, tea.WithAltScreen())
	final, err := p.Run()
	if err != nil {
		return "", err
	}
	return final.(menuModel).selected, nil
}
