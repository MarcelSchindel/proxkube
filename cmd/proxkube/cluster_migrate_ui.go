package main

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type migSubState int

const (
	migMenu          migSubState = iota
	migExportConfirm             // confirm export destination path
	migExportRunning
	migExportDone
	migImportInput // type local file path
	migImportConfirm
	migImportRunning
	migImportOutput
)

// ── model ─────────────────────────────────────────────────────────────────────

type clusterMigrateUIModel struct {
	cfg          runtimeConfig
	sub          migSubState
	width        int
	height       int
	spinFrame    int
	menuCursor   int    // 0=Export, 1=Import
	exportPath   string // destination for export
	importPath   string // user-typed source file
	liveLines    []string
	streamReader tea.Cmd
	outTitle     string
	outErr       error
	scroll       int
	backToMenu   bool
}

func newClusterMigrateUIModel(cfg runtimeConfig) clusterMigrateUIModel {
	ts := time.Now().UTC().Format("20060102-150405")
	return clusterMigrateUIModel{
		cfg:        cfg,
		sub:        migMenu,
		exportPath: fmt.Sprintf("/tmp/proxkube-migrate-%s.db", ts),
	}
}

// ── messages ──────────────────────────────────────────────────────────────────

type migLiveLineMsg string

type migDoneMsg struct {
	title string
	err   error
}

// ── commands ──────────────────────────────────────────────────────────────────

func migExportCmd(cfg runtimeConfig, localPath string) tea.Cmd {
	lineCh := make(chan string, 64)
	doneCh := make(chan error, 1)
	go func() {
		err := exportClusterSnapshot(cfg, localPath, func(l string) { lineCh <- l })
		close(lineCh)
		doneCh <- err
	}()
	title := "Export Complete"
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return migLiveLineMsg(l)
		}
		err := <-doneCh
		if err != nil {
			title = "Export Failed"
		}
		return migDoneMsg{title: title, err: err}
	}
}

func migImportCmd(cfg runtimeConfig, localPath string) tea.Cmd {
	lineCh := make(chan string, 64)
	doneCh := make(chan error, 1)
	go func() {
		err := importClusterSnapshot(cfg, localPath, func(l string) { lineCh <- l })
		close(lineCh)
		doneCh <- err
	}()
	title := "Restore Complete"
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return migLiveLineMsg(l)
		}
		err := <-doneCh
		if err != nil {
			title = "Restore Failed"
		}
		return migDoneMsg{title: title, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m clusterMigrateUIModel) update(msg tea.Msg) (clusterMigrateUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case migLiveLineMsg:
		m.liveLines = append(m.liveLines, string(msg))
		if m.streamReader != nil {
			return m, m.streamReader
		}

	case migDoneMsg:
		m.streamReader = nil
		m.outTitle = msg.title
		m.outErr = msg.err
		m.scroll = 0
		if m.sub == migExportRunning {
			m.sub = migExportDone
		} else {
			m.sub = migImportOutput
		}

	case tea.KeyMsg:
		switch m.sub {
		case migMenu:
			return m.handleMenuKey(msg)
		case migExportConfirm:
			return m.handleExportConfirmKey(msg)
		case migExportRunning, migImportRunning:
			// no-op
		case migExportDone, migImportOutput:
			switch msg.String() {
			case "ctrl+c", "q", "esc", "backspace", "enter":
				m.backToMenu = true
			}
			m.handleOutputScroll(msg)
		case migImportInput:
			return m.handleImportInputKey(msg)
		case migImportConfirm:
			switch msg.String() {
			case "ctrl+c", "q", "esc", "backspace", "n", "N":
				m.sub = migImportInput
			case "y", "Y", "enter":
				m.sub = migImportRunning
				m.liveLines = nil
				m.outTitle = "Restoring cluster state…"
				m.streamReader = migImportCmd(m.cfg, m.importPath)
				return m, m.streamReader
			}
		}
	}
	return m, nil
}

func (m clusterMigrateUIModel) handleMenuKey(msg tea.KeyMsg) (clusterMigrateUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "up", "k":
		if m.menuCursor > 0 {
			m.menuCursor--
		}
	case "down", "j":
		if m.menuCursor < 1 {
			m.menuCursor++
		}
	case "enter", " ":
		switch m.menuCursor {
		case 0:
			m.sub = migExportConfirm
		case 1:
			m.importPath = ""
			m.sub = migImportInput
		}
	}
	return m, nil
}

func (m clusterMigrateUIModel) handleExportConfirmKey(msg tea.KeyMsg) (clusterMigrateUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "n", "N":
		m.sub = migMenu
	case "y", "Y", "enter":
		m.sub = migExportRunning
		m.liveLines = nil
		m.outTitle = "Exporting cluster state…"
		m.streamReader = migExportCmd(m.cfg, m.exportPath)
		return m, m.streamReader
	default:
		// allow editing export path
		if msg.Type == tea.KeyBackspace {
			if len(m.exportPath) > 0 {
				m.exportPath = m.exportPath[:len(m.exportPath)-1]
			}
		} else {
			for _, r := range msg.String() {
				if !unicode.IsControl(r) {
					m.exportPath += string(r)
				}
			}
		}
	}
	return m, nil
}

func (m clusterMigrateUIModel) handleImportInputKey(msg tea.KeyMsg) (clusterMigrateUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		if m.importPath == "" {
			m.sub = migMenu
		} else {
			m.importPath = m.importPath[:len(m.importPath)-1]
		}
	case "enter":
		if strings.TrimSpace(m.importPath) != "" {
			m.sub = migImportConfirm
		}
	default:
		if msg.Type == tea.KeyBackspace {
			if len(m.importPath) > 0 {
				m.importPath = m.importPath[:len(m.importPath)-1]
			}
		} else {
			for _, r := range msg.String() {
				if !unicode.IsControl(r) {
					m.importPath += string(r)
				}
			}
		}
	}
	return m, nil
}

func (m *clusterMigrateUIModel) handleOutputScroll(msg tea.KeyMsg) {
	vis := m.visLines()
	total := len(m.buildOutputLines(m.innerWidth()))
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "up", "k":
		if m.scroll > 0 {
			m.scroll--
		}
	case "down", "j":
		if m.scroll < maxScroll {
			m.scroll++
		}
	case "g", "home":
		m.scroll = 0
	case "G", "end":
		m.scroll = maxScroll
	}
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m clusterMigrateUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m clusterMigrateUIModel) visLines() int {
	h := m.height
	if h < 12 {
		h = 12
	}
	v := h - 6
	if v < 1 {
		v = 1
	}
	return v
}

func (m clusterMigrateUIModel) buildOutputLines(inner int) []string {
	var lines []string
	if m.outErr != nil {
		lines = append(lines, "  "+etcdRedStyle.Render("✗  "+m.outTitle))
		for _, wl := range wrapToWidth(m.outErr.Error(), inner) {
			lines = append(lines, "  "+etcdDimStyle.Render(wl))
		}
		lines = append(lines, "")
	} else {
		lines = append(lines, "  "+etcdGreenStyle.Render("✓  "+m.outTitle))
		lines = append(lines, "")
	}
	for _, l := range m.liveLines {
		for _, wl := range wrapToWidth(l, inner) {
			lines = append(lines, "  "+etcdMutedStyle.Render(wl))
		}
	}
	return lines
}

func (m clusterMigrateUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	inner := w - 4
	title := etcdTitleStyle.Render("  🚚  Cluster Migrate — " + m.cfg.ClusterName)
	border := etcdDimStyle.Render("  " + strings.Repeat("─", inner))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case migMenu:
		lines = append(lines, m.viewMenu()...)

	case migExportConfirm:
		lines = append(lines,
			"  "+etcdHeaderStyle.Render("Export cluster state"),
			"",
			"  "+etcdMutedStyle.Render("Will create a fresh etcd snapshot and download it to:"),
			"",
			"  → "+etcdAmberStyle.Render(m.exportPath)+"█",
			"",
			"  "+etcdMutedStyle.Render("Edit the path above or press y to confirm."),
			"  "+etcdAmberStyle.Render("Press y to start, esc to cancel."),
		)

	case migExportRunning, migImportRunning:
		lines = append(lines, m.viewMigrateRunning(inner)...)

	case migExportDone, migImportOutput:
		lines = append(lines, m.viewMigrateOutput(inner)...)

	case migImportInput:
		lines = append(lines,
			"  "+etcdHeaderStyle.Render("Restore cluster state from file"),
			"",
			"  "+etcdMutedStyle.Render("Enter the local path of the .db snapshot file:"),
			"",
			"  → "+etcdAmberStyle.Render(m.importPath)+"█",
		)

	case migImportConfirm:
		lines = append(lines,
			"  "+etcdHeaderStyle.Render("Confirm restore"),
			"",
			"  "+etcdMutedStyle.Render("Source : ")+etcdAmberStyle.Render(m.importPath),
			"  "+etcdMutedStyle.Render("Target : ")+etcdAmberStyle.Render(m.cfg.ClusterName),
			"",
			"  "+etcdRedStyle.Render("⚠  DESTRUCTIVE: all cluster state after the snapshot time will be lost."),
			"",
			"  "+etcdAmberStyle.Render("Press y to confirm, esc to cancel."),
		)
	}

	hint := ""
	switch m.sub {
	case migMenu:
		hint = "↑↓ / j k  select    enter  choose    esc  back"
	case migExportConfirm:
		hint = "type to edit path    y  confirm    esc  cancel"
	case migImportInput:
		hint = "type file path    enter  continue    esc  back"
	case migImportConfirm:
		hint = "y  confirm    esc  cancel"
	case migExportDone, migImportOutput:
		hint = "↑↓ / j k  scroll    enter / esc  back"
	}
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+etcdDimStyle.Render(hint))
	}
	return strings.Join(lines, "\n")
}

func (m clusterMigrateUIModel) viewMenu() []string {
	options := []string{
		"📤  Export  — snapshot current cluster → download to local file",
		"📥  Restore — upload local .db file → restore to this cluster",
	}
	var lines []string
	lines = append(lines, "  "+etcdHeaderStyle.Render("Cluster Migration"))
	lines = append(lines, "")
	for i, opt := range options {
		if i == m.menuCursor {
			lines = append(lines, "  "+etcdAmberStyle.Render("▶ "+opt))
		} else {
			lines = append(lines, "  "+etcdMutedStyle.Render("  "+opt))
		}
	}
	return lines
}

// viewMigrateRunning renders the live-streaming output for an in-progress export/import.
func (m clusterMigrateUIModel) viewMigrateRunning(inner int) []string {
	spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
	vis := m.visLines() - 2
	if vis < 1 {
		vis = 1
	}
	var rendered []string
	for _, l := range m.liveLines {
		for _, wl := range wrapToWidth(l, inner) {
			rendered = append(rendered, "  "+etcdMutedStyle.Render(wl))
		}
	}
	start := 0
	if len(rendered) > vis {
		start = len(rendered) - vis
	}
	lines := make([]string, 0, 2+(len(rendered)-start))
	lines = append(lines,
		"  "+etcdAmberStyle.Render(spin)+"  "+etcdAmberStyle.Render(m.outTitle),
		"",
	)
	return append(lines, rendered[start:]...)
}

// viewMigrateOutput renders the scrollable completed-output view.
func (m clusterMigrateUIModel) viewMigrateOutput(inner int) []string {
	outLines := m.buildOutputLines(inner)
	vis := m.visLines()
	total := len(outLines)
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.scroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	end := scroll + vis
	if end > total {
		end = total
	}
	return outLines[scroll:end]
}
