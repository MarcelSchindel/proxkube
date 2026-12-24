package main

import (
	"fmt"
	"strings"

	bkup "github.com/MarcelSchindel/proxkube/internal/addon/backup"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	etcdCronRemotePath = bkup.EtcdCronRemotePath
	vmCronRemotePath   = bkup.VMCronRemotePath
)

// ── sub-states ────────────────────────────────────────────────────────────────

type backupSchedSubState int

const (
	backupSchedLoading backupSchedSubState = iota
	backupSchedViewing
	backupSchedRunning
	backupSchedOutput
)

// ── defaults ──────────────────────────────────────────────────────────────────

const (
	defaultEtcdSchedule  = "0 3 * * *" // 03:00 UTC daily
	defaultEtcdRetention = 7
	defaultVMSchedule    = "0 4 * * 0" // 04:00 UTC Sunday
	defaultVMRetention   = 4
	defaultVMPrefix      = "auto"
)

// ── model ─────────────────────────────────────────────────────────────────────

type backupSchedUIModel struct {
	cfg        runtimeConfig
	sub        backupSchedSubState
	width      int
	height     int
	spinFrame  int
	items      []backupStatus
	outTitle   string
	outErr     error
	backToMenu bool
}

func newBackupSchedUIModel(cfg runtimeConfig) backupSchedUIModel {
	return backupSchedUIModel{cfg: cfg, sub: backupSchedLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type backupSchedLoadedMsg struct {
	items []backupStatus
	err   error
}

type backupSchedDoneMsg struct {
	title string
	err   error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m backupSchedUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		items, err := gatherBackupSchedule(cfg)
		return backupSchedLoadedMsg{items: items, err: err}
	}
}

func backupSchedToggleCmd(cfg runtimeConfig, kind backupKind, enable bool) tea.Cmd {
	return func() tea.Msg {
		var err error
		var title string
		switch kind {
		case backupKindEtcd:
			if enable {
				err = applyEtcdBackupSchedule(cfg, defaultEtcdSchedule, defaultEtcdRetention, func(string) {})
				title = "etcd backup schedule enabled"
			} else {
				err = removeEtcdBackupSchedule(cfg, func(string) {})
				title = "etcd backup schedule disabled"
			}
		case backupKindVM:
			if enable {
				err = applyVMBackupSchedule(cfg, defaultVMSchedule, defaultVMRetention, defaultVMPrefix, func(string) {})
				title = "VM backup schedule enabled"
			} else {
				err = removeVMBackupSchedule(cfg, func(string) {})
				title = "VM backup schedule disabled"
			}
		}
		if err != nil {
			title = "Apply failed"
		}
		return backupSchedDoneMsg{title: title, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m backupSchedUIModel) update(msg tea.Msg) (backupSchedUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case backupSchedLoadedMsg:
		m.items = msg.items
		if msg.err != nil {
			m.outErr = msg.err
			m.outTitle = "Load Error"
			m.sub = backupSchedOutput
		} else {
			m.sub = backupSchedViewing
		}

	case backupSchedDoneMsg:
		m.outTitle = msg.title
		m.outErr = msg.err
		m.sub = backupSchedOutput

	case tea.KeyMsg:
		switch m.sub {
		case backupSchedViewing:
			return m.handleViewKey(msg)
		case backupSchedOutput:
			switch msg.String() {
			case "ctrl+c", "q", "esc", "backspace", "enter":
				m.sub = backupSchedLoading
				return m, m.loadCmd()
			}
		case backupSchedLoading, backupSchedRunning:
			if msg.String() == "ctrl+c" {
				m.backToMenu = true
			}
		}
	}
	return m, nil
}

func (m backupSchedUIModel) handleViewKey(msg tea.KeyMsg) (backupSchedUIModel, tea.Cmd) {
	key := msg.String()
	switch key {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "r", "R":
		m.sub = backupSchedLoading
		return m, m.loadCmd()
	case "e", "E":
		// toggle etcd
		enable := true
		for _, it := range m.items {
			if it.Kind == backupKindEtcd && it.Installed {
				enable = false
				break
			}
		}
		m.sub = backupSchedRunning
		m.outTitle = "Applying etcd schedule…"
		return m, backupSchedToggleCmd(m.cfg, backupKindEtcd, enable)
	case "v", "V":
		enable := true
		for _, it := range m.items {
			if it.Kind == backupKindVM && it.Installed {
				enable = false
				break
			}
		}
		m.sub = backupSchedRunning
		m.outTitle = "Applying VM schedule…"
		return m, backupSchedToggleCmd(m.cfg, backupKindVM, enable)
	}
	return m, nil
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m backupSchedUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	inner := w - 4
	title := etcdTitleStyle.Render("  ⏰  Backup Scheduler — " + m.cfg.ClusterName)
	border := etcdDimStyle.Render("  " + strings.Repeat("─", inner))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case backupSchedLoading:
		spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
		lines = append(lines, "  "+etcdAmberStyle.Render(spin)+"  "+
			etcdMutedStyle.Render("Reading /etc/cron.d on control plane and Proxmox host…"))

	case backupSchedViewing:
		lines = append(lines, m.viewCards(inner)...)

	case backupSchedRunning:
		spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
		lines = append(lines, "  "+etcdAmberStyle.Render(spin)+"  "+etcdAmberStyle.Render(m.outTitle))

	case backupSchedOutput:
		lines = append(lines, m.viewOutput(inner)...)
	}

	hint := ""
	switch m.sub {
	case backupSchedViewing:
		hint = "e  toggle etcd    v  toggle vm    r  refresh    esc  back"
	case backupSchedOutput:
		hint = "enter / esc  back"
	}
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+etcdDimStyle.Render(hint))
	}
	return strings.Join(lines, "\n")
}

func (m backupSchedUIModel) viewCards(inner int) []string {
	lines := make([]string, 0, 2+len(m.items))
	lines = append(lines,
		"  "+etcdMutedStyle.Render(
			"Cron entries are written to /etc/cron.d — they survive reboots and don't require proxkube to be installed on the host."),
		"",
	)
	for _, it := range m.items {
		lines = append(lines, m.viewOneCard(it, inner)...)
		lines = append(lines, "")
	}
	lines = append(lines,
		"  "+etcdMutedStyle.Render("Defaults when enabling:"),
		"  "+etcdDimStyle.Render(fmt.Sprintf("    etcd  %s  keep %d", defaultEtcdSchedule, defaultEtcdRetention)),
		"  "+etcdDimStyle.Render(fmt.Sprintf("    vm    %s  keep %d  (snapshot prefix %q)",
			defaultVMSchedule, defaultVMRetention, defaultVMPrefix)),
		"",
		"  "+etcdMutedStyle.Render("Edit schedules directly via CLI:"),
		"  "+etcdDimStyle.Render("    proxkube backup-schedule enable-etcd --schedule \"<cron>\" --keep <n>"),
		"  "+etcdDimStyle.Render("    proxkube backup-schedule enable-vm   --schedule \"<cron>\" --keep <n>"),
	)
	return lines
}

func (m backupSchedUIModel) viewOneCard(it backupStatus, inner int) []string {
	var lines []string
	headLabel := fmt.Sprintf("%s backup", strings.ToUpper(it.Kind.String()))
	state := etcdRedStyle.Render("disabled")
	if it.Installed {
		state = etcdGreenStyle.Render("enabled")
	}
	hostStyled := etcdDimStyle.Render(it.Host)
	lines = append(lines, "  "+etcdHeaderStyle.Render(headLabel)+"   "+state+"   "+hostStyled)

	if it.Err != "" {
		lines = append(lines, "    "+etcdRedStyle.Render("error: "+it.Err))
		return lines
	}

	if it.Installed {
		lines = append(lines,
			"    "+etcdMutedStyle.Render("schedule:  ")+etcdGreenStyle.Render(it.Schedule),
			"    "+etcdMutedStyle.Render("retention: ")+etcdGreenStyle.Render(fmt.Sprintf("%d", it.Retention)),
			"    "+etcdDimStyle.Render("script:    "+it.ScriptPath),
		)
	} else {
		lines = append(lines, "    "+etcdDimStyle.Render("no cron entry at "+cronPathForKind(it.Kind)))
	}
	return lines
}

func cronPathForKind(kind backupKind) string {
	switch kind {
	case backupKindEtcd:
		return etcdCronRemotePath
	case backupKindVM:
		return vmCronRemotePath
	}
	return ""
}

func (m backupSchedUIModel) viewOutput(inner int) []string {
	var lines []string
	if m.outErr != nil {
		lines = append(lines, "  "+etcdRedStyle.Render("✗  "+m.outTitle))
		for _, wl := range wrapToWidth(m.outErr.Error(), inner) {
			lines = append(lines, "  "+etcdDimStyle.Render(wl))
		}
	} else {
		lines = append(lines, "  "+etcdGreenStyle.Render("✓  "+m.outTitle))
	}
	return lines
}
