package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type etcdSnapSubState int

const (
	etcdSnapLoading        etcdSnapSubState = iota
	etcdSnapList                            // browsing existing snapshots
	etcdSnapConfirmDelete                   // confirm deletion dialog
	etcdSnapConfirmRestore                  // confirm restore dialog
	etcdSnapRunning                         // creating / deleting / restoring (streaming)
	etcdSnapOutput                          // result panel
)

// ── model ─────────────────────────────────────────────────────────────────────

type etcdSnapUIModel struct {
	cfg          runtimeConfig
	sub          etcdSnapSubState
	width        int
	height       int
	spinFrame    int
	data         etcdSnapshotData
	cursor       int
	liveLines    []string
	streamReader tea.Cmd // re-issued on each liveLineMsg to keep the channel draining
	outTitle     string
	outLines     []string
	outErr       error
	backToMenu   bool
}

func newEtcdSnapUIModel(cfg runtimeConfig) etcdSnapUIModel {
	return etcdSnapUIModel{cfg: cfg, sub: etcdSnapLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type etcdSnapLoadedMsg struct {
	data etcdSnapshotData
	err  error
}

type etcdSnapLiveLineMsg string

type etcdSnapDoneMsg struct {
	title string
	lines []string
	err   error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m etcdSnapUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherEtcdSnapshots(cfg)
		return etcdSnapLoadedMsg{data: data, err: err}
	}
}

func etcdSnapRunCreate(cfg runtimeConfig) tea.Cmd {
	return func() tea.Msg {
		var collected []string
		err := createEtcdSnapshot(cfg, func(l string) {
			collected = append(collected, l)
		})
		title := "etcd Snapshot Created"
		if err != nil {
			title = "Snapshot Failed"
		}
		return etcdSnapDoneMsg{title: title, lines: collected, err: err}
	}
}

func etcdSnapRunDelete(cfg runtimeConfig, snapName string) tea.Cmd {
	return func() tea.Msg {
		err := deleteEtcdSnapshot(cfg, snapName)
		title := "Snapshot Deleted: " + snapName
		if err != nil {
			title = "Delete Failed"
		}
		return etcdSnapDoneMsg{title: title, err: err}
	}
}

// etcdSnapRunRestore streams progress lines through a channel so the spinner
// can show live progress during the multi-minute restore. Pattern mirrors
// vmSnapRunCreateAll in vm_snapshot_ui.go.
func etcdSnapRunRestore(cfg runtimeConfig, snapName string) tea.Cmd {
	lineCh := make(chan string, 64)
	doneCh := make(chan error, 1)
	go func() {
		err := restoreEtcdSnapshot(cfg, snapName, func(l string) {
			lineCh <- l
		})
		close(lineCh)
		doneCh <- err
	}()
	title := "etcd Restored From: " + snapName
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return etcdSnapLiveLineMsg(l)
		}
		err := <-doneCh
		if err != nil {
			title = "Restore Failed"
		}
		return etcdSnapDoneMsg{title: title, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m etcdSnapUIModel) update(msg tea.Msg) (etcdSnapUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case etcdSnapLoadedMsg:
		m.data = msg.data
		m.cursor = 0
		if msg.err != nil {
			m.outTitle = "Load Error"
			m.outErr = msg.err
			m.sub = etcdSnapOutput
		} else {
			m.sub = etcdSnapList
		}

	case etcdSnapLiveLineMsg:
		m.liveLines = append(m.liveLines, string(msg))
		// re-issue the reader to drain the next line from the channel
		if m.streamReader != nil {
			return m, m.streamReader
		}

	case etcdSnapDoneMsg:
		m.streamReader = nil
		m.outTitle = msg.title
		m.outLines = msg.lines
		m.outErr = msg.err
		m.sub = etcdSnapOutput

	case tea.KeyMsg:
		switch m.sub {
		case etcdSnapList:
			return m.handleListKey(msg)
		case etcdSnapConfirmDelete:
			return m.handleConfirmKey(msg)
		case etcdSnapConfirmRestore:
			return m.handleConfirmRestoreKey(msg)
		case etcdSnapRunning:
			// no-op while running
		case etcdSnapOutput:
			switch msg.String() {
			case "ctrl+c", "q", "esc", "backspace", "enter":
				m.sub = etcdSnapLoading
				return m, m.loadCmd()
			}
		}
	}
	return m, nil
}

func (m etcdSnapUIModel) handleListKey(msg tea.KeyMsg) (etcdSnapUIModel, tea.Cmd) {
	n := len(m.data.Snapshots)
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < n {
			m.cursor++
		}
	case "c", "n":
		// create new snapshot
		m.sub = etcdSnapRunning
		m.liveLines = nil
		m.outTitle = "Creating etcd Snapshot…"
		return m, etcdSnapRunCreate(m.cfg)
	case "d", "delete":
		if n > 0 && m.cursor < n {
			m.sub = etcdSnapConfirmDelete
		}
	case "R":
		if n > 0 && m.cursor < n {
			m.sub = etcdSnapConfirmRestore
		}
	case "r":
		m.sub = etcdSnapLoading
		return m, m.loadCmd()
	}
	return m, nil
}

func (m etcdSnapUIModel) handleConfirmRestoreKey(msg tea.KeyMsg) (etcdSnapUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "n", "N":
		m.sub = etcdSnapList
	case "y", "Y", "enter":
		if m.cursor < len(m.data.Snapshots) {
			snap := m.data.Snapshots[m.cursor]
			m.sub = etcdSnapRunning
			m.liveLines = nil
			m.outTitle = "Restoring etcd from " + snap.Name + "…"
			m.streamReader = etcdSnapRunRestore(m.cfg, snap.Name)
			return m, m.streamReader
		}
	}
	return m, nil
}

func (m etcdSnapUIModel) handleConfirmKey(msg tea.KeyMsg) (etcdSnapUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "n", "N":
		m.sub = etcdSnapList
	case "y", "Y", "enter":
		if m.cursor < len(m.data.Snapshots) {
			snap := m.data.Snapshots[m.cursor]
			m.sub = etcdSnapRunning
			m.liveLines = nil
			return m, etcdSnapRunDelete(m.cfg, snap.Name)
		}
	}
	return m, nil
}

// ── styles ────────────────────────────────────────────────────────────────────

var (
	etcdTitleStyle    = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	etcdHeaderStyle   = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	etcdDimStyle      = lipgloss.NewStyle().Foreground(clrDim)
	etcdMutedStyle    = lipgloss.NewStyle().Foreground(clrMuted)
	etcdGreenStyle    = lipgloss.NewStyle().Foreground(clrGreen)
	etcdAmberStyle    = lipgloss.NewStyle().Foreground(clrAmber)
	etcdRedStyle      = lipgloss.NewStyle().Foreground(clrRed)
	etcdCursorStyle   = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	etcdSelectedStyle = lipgloss.NewStyle().Foreground(tui.ColorSelect)
)

// ── view ──────────────────────────────────────────────────────────────────────

func (m etcdSnapUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}

	title := etcdTitleStyle.Render("  🗄  etcd Snapshots — " + m.cfg.ClusterName)
	border := etcdDimStyle.Render("  " + strings.Repeat("─", w-4))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case etcdSnapLoading:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+etcdMutedStyle.Render("Listing snapshots on control-plane…"))

	case etcdSnapList:
		lines = append(lines, m.viewList()...)

	case etcdSnapConfirmDelete:
		lines = append(lines, m.viewConfirmDelete()...)

	case etcdSnapConfirmRestore:
		lines = append(lines, m.viewConfirmRestore()...)

	case etcdSnapRunning:
		spin := lipgloss.NewStyle().Foreground(clrAmber).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+etcdAmberStyle.Render(m.outTitle))
		lines = append(lines, "")
		for _, l := range m.liveLines {
			for _, wl := range wrapToWidth(l, w-4) {
				lines = append(lines, "  "+etcdMutedStyle.Render(wl))
			}
		}

	case etcdSnapOutput:
		lines = append(lines, m.viewOutput(w-4)...)
	}

	hint := ""
	switch m.sub {
	case etcdSnapList:
		hint = "c new    d delete    R restore    r refresh    ↑↓ navigate    esc back"
	case etcdSnapConfirmDelete:
		hint = "y confirm delete    n / esc cancel"
	case etcdSnapConfirmRestore:
		hint = "y confirm restore    n / esc cancel"
	case etcdSnapOutput:
		hint = "enter / esc  back to list"
	}
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+etcdDimStyle.Render(hint))
	}

	return strings.Join(lines, "\n")
}

func (m etcdSnapUIModel) viewList() []string {
	var lines []string

	dir := m.data.BackupDir
	lines = append(lines, "  "+etcdMutedStyle.Render("Backup dir: ")+etcdHeaderStyle.Render(dir))
	lines = append(lines, "")

	if len(m.data.Snapshots) == 0 {
		lines = append(lines, "  "+etcdMutedStyle.Render("No snapshots found."))
		lines = append(lines, "  "+etcdMutedStyle.Render("Press  c  to create a new snapshot."))
		return lines
	}

	// header
	lines = append(lines, "  "+
		etcdHeaderStyle.Render(fmt.Sprintf("  %-40s  %-22s  %s", "FILENAME", "CREATED", "SIZE")))
	lines = append(lines, "  "+etcdDimStyle.Render(strings.Repeat("─", 76)))

	for i, snap := range m.data.Snapshots {
		isCursor := i == m.cursor
		prefix := "   "
		if isCursor {
			prefix = etcdCursorStyle.Render("▶  ")
		}

		age := formatAge(snap.ModTime)
		sizeStr := fmtBytes(uint64(snap.Size))
		created := snap.ModTime.Local().Format("2006-01-02 15:04:05") + "  " + etcdDimStyle.Render("("+age+")")

		var nameSt, dateSt, sizeSt string
		if isCursor {
			nameSt = etcdSelectedStyle.Render(fmt.Sprintf("%-40s", strTrunc(snap.Name, 40)))
			dateSt = etcdSelectedStyle.Render(fmt.Sprintf("%-24s", created))
			sizeSt = etcdSelectedStyle.Render(sizeStr)
		} else {
			nameSt = etcdMutedStyle.Render(fmt.Sprintf("%-40s", strTrunc(snap.Name, 40)))
			dateSt = etcdDimStyle.Render(fmt.Sprintf("%-24s", created))
			sizeSt = etcdDimStyle.Render(sizeStr)
		}
		lines = append(lines, "  "+prefix+nameSt+"  "+dateSt+"  "+sizeSt)
	}
	return lines
}

func (m etcdSnapUIModel) viewConfirmRestore() []string {
	var lines []string
	if m.cursor >= len(m.data.Snapshots) {
		return lines
	}
	snap := m.data.Snapshots[m.cursor]
	lines = append(lines,
		"  "+etcdRedStyle.Render("⚠  DESTRUCTIVE: Restore etcd from snapshot?"),
		"",
		"  "+etcdMutedStyle.Render(snap.Name),
		"  "+etcdDimStyle.Render(snap.ModTime.Local().Format("2006-01-02 15:04:05")+
			"  "+fmtBytes(uint64(snap.Size))+
			"  ("+formatAge(snap.ModTime)+")"),
		"",
		"  "+etcdRedStyle.Render("This will ROLL THE CLUSTER BACK to the snapshot state."),
		"  "+etcdRedStyle.Render("All changes written after the snapshot time will be lost."),
		"",
		"  "+etcdMutedStyle.Render("During the restore:"),
		"  "+etcdMutedStyle.Render("  • kube-apiserver and etcd will be stopped on the control plane"),
		"  "+etcdMutedStyle.Render("  • the current /var/lib/etcd will be moved to /var/lib/etcd-prerestore-<ts>"),
		"  "+etcdMutedStyle.Render("  • etcdutl will rebuild the data dir from the snapshot"),
		"  "+etcdMutedStyle.Render("  • the static pods will be restarted and cluster health verified"),
		"",
		"  "+etcdAmberStyle.Render("Press y to confirm, n or esc to cancel."),
	)
	if m.cfg.CPCount > 1 {
		lines = append(lines, "",
			"  "+etcdRedStyle.Render(fmt.Sprintf("⚠  Multi-CP cluster detected (CPCount=%d).", m.cfg.CPCount)),
			"  "+etcdRedStyle.Render("   Automated multi-CP restore is not yet supported — the run will fail."),
		)
	}
	return lines
}

func (m etcdSnapUIModel) viewConfirmDelete() []string {
	lines := make([]string, 0, 8)
	if m.cursor >= len(m.data.Snapshots) {
		return lines
	}
	snap := m.data.Snapshots[m.cursor]
	lines = append(lines,
		"  "+etcdAmberStyle.Render("⚠  Delete snapshot?"),
		"",
		"  "+etcdMutedStyle.Render(snap.Name),
		"  "+etcdDimStyle.Render(snap.ModTime.Local().Format("2006-01-02 15:04:05")+
			"  "+fmtBytes(uint64(snap.Size))),
		"",
		"  "+etcdRedStyle.Render("This action cannot be undone."),
		"",
		"  "+etcdAmberStyle.Render("Press y to confirm, n or esc to cancel."),
	)
	return lines
}

func (m etcdSnapUIModel) viewOutput(innerWidth int) []string {
	var lines []string
	if m.outErr != nil {
		lines = append(lines, "  "+etcdRedStyle.Render("✗  "+m.outTitle))
		for _, wl := range wrapToWidth(m.outErr.Error(), innerWidth) {
			lines = append(lines, "  "+etcdDimStyle.Render(wl))
		}
		if len(m.outLines) > 0 {
			lines = append(lines, "")
			for _, l := range m.outLines {
				for _, wl := range wrapToWidth(l, innerWidth) {
					lines = append(lines, "  "+etcdDimStyle.Render(wl))
				}
			}
		}
	} else {
		lines = append(lines, "  "+etcdGreenStyle.Render("✓  "+m.outTitle))
		for _, l := range m.outLines {
			for _, wl := range wrapToWidth(l, innerWidth) {
				lines = append(lines, "  "+etcdMutedStyle.Render(wl))
			}
		}
	}
	return lines
}

func formatAge(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
