package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

func (m gitopsUIModel) update(msg tea.Msg) (gitopsUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case gitopsStatusLoadedMsg:
		return m.handleStatusLoaded(msg), nil
	case gitopsLineMsg:
		m.setupLines = append(m.setupLines, string(msg))
		return m, m.streamReader
	case gitopsDoneMsg:
		m.setupDone = true
		m.setupErr = msg.err
		m.streamReader = nil
	case gitopsEnforcePrereqMsg:
		return m.handleEnforcePrereq(msg), nil
	case gitopsEnforceSavedMsg:
		return m.handleEnforceSaved(msg), nil
	case gitopsSyncRowDoneMsg:
		return m.handleSyncRowDone(msg)
	case gitopsSyncAllDoneMsg:
		return m.handleSyncAllDone(msg)
	case gitopsHistoryLoadedMsg:
		m.historyLoading = false
		m.historyAddon = msg.addon
		m.historyRows = msg.rows
		m.historyErr = msg.err
		m.historyCursor = 0
	case gitopsRollbackDoneMsg:
		m.historyRolling = false
		m.historyRollDone = true
		m.historyRollErr = msg.err
	case gitopsValuesFetchedMsg:
		return m.handleValuesFetched(msg)
	case gitopsEditorReturnMsg:
		m.valuesSaving = true
		return m, m.saveValuesCmd(m.valuesAddon, msg.newContent, msg.sha)
	case gitopsValuesSavedMsg:
		m.valuesSaving = false
		m.valuesDone = true
		if msg.err != nil {
			m.valuesResult = "✗  " + msg.err.Error()
		} else {
			m.valuesResult = "✓  values.yaml saved, ArgoCD sync triggered"
		}

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc", "backspace":
			if m.enforceSaving || (m.sub == gitopsViewSetup && !m.setupDone) {
				return m, nil
			}
			if m.sub == gitopsViewHistory || m.sub == gitopsViewValues {
				m.sub = gitopsViewStatus
				return m, nil
			}
			m.backToMenu = true
			return m, nil
		}
		switch m.sub {
		case gitopsViewStatus:
			return m.updateStatus(msg)
		case gitopsViewSetup:
			return m.updateSetup(msg)
		case gitopsViewEnforce:
			return m.updateEnforce(msg)
		case gitopsViewHistory:
			return m.updateHistory(msg)
		case gitopsViewValues:
			return m.updateValues(msg)
		}
	}
	return m, nil
}

func (m gitopsUIModel) updateStatus(msg tea.KeyMsg) (gitopsUIModel, tea.Cmd) {
	if m.statusLoading || m.syncingApp != "" {
		return m, nil
	}
	total := len(m.statusRows)

	switch msg.String() {
	case "up", "k":
		if m.statusCursor > 0 {
			m.statusCursor--
		}
	case "down", "j":
		if m.statusCursor < total-1 {
			m.statusCursor++
		}
	case "g", "home":
		m.statusCursor = 0
	case "G", "end":
		m.statusCursor = max0(total - 1)
	case "r":
		m.statusLoading = true
		m.statusMsg = ""
		return m, m.loadStatusCmd()

	case "s":
		// Sync selected app (managed rows only)
		if row := m.selectedManagedRow(); row != nil {
			m.syncingApp = row.name
			m.statusMsg = hlHintSt.Render("triggering sync: " + row.name + "…")
			return m, m.syncRowCmd(row.name)
		}
	case "S":
		m.syncingApp = "__all__"
		m.statusMsg = hlHintSt.Render("triggering sync for all managed apps…")
		return m, m.syncAllCmd()

	case "h":
		if row := m.selectedManagedRow(); row != nil {
			m.historyAddon = row.name
			m.historyLoading = true
			m.historyRollDone = false
			m.historyRollErr = nil
			m.historyCursor = 0
			m.sub = gitopsViewHistory
			return m, m.loadHistoryCmd(row.name)
		}

	case "e":
		if row := m.selectedManagedRow(); row != nil {
			addon := strings.TrimPrefix(row.name, "proxkube-")
			if !gitopsManifestOnlyAddons[addon] {
				m.valuesAddon = addon
				m.valuesLoading = true
				m.valuesDone = false
				m.valuesErr = nil
				m.valuesResult = ""
				m.sub = gitopsViewValues
				return m, m.fetchValuesCmd(addon)
			}
		}
	}

	// Keep cursor in scroll view
	m.adjustStatusScroll()
	return m, nil
}

func (m *gitopsUIModel) adjustStatusScroll() {
	const headerLines = 6
	cursorLine := headerLines + m.statusCursor
	vis := m.visLines()
	if cursorLine < m.statusScroll {
		m.statusScroll = cursorLine
	}
	if cursorLine >= m.statusScroll+vis {
		m.statusScroll = cursorLine - vis + 1
	}
}

func (m gitopsUIModel) selectedManagedRow() *gitopsStatusRow {
	if m.statusCursor < 0 || m.statusCursor >= len(m.statusRows) {
		return nil
	}
	row := &m.statusRows[m.statusCursor]
	if row.category == "managed" {
		return row
	}
	return nil
}

func (m gitopsUIModel) updateSetup(msg tea.KeyMsg) (gitopsUIModel, tea.Cmd) {
	if !m.setupDone {
		return m, nil
	}
	vis := m.visLines()
	maxScroll := len(m.setupLines) + 3 - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "up", "k":
		if m.setupScroll > 0 {
			m.setupScroll--
		}
	case "down", "j":
		if m.setupScroll < maxScroll {
			m.setupScroll++
		}
	case "g", "home":
		m.setupScroll = 0
	case "G", "end":
		m.setupScroll = maxScroll
	case "pgup":
		m.setupScroll -= vis
		if m.setupScroll < 0 {
			m.setupScroll = 0
		}
	case "pgdown":
		m.setupScroll += vis
		if m.setupScroll > maxScroll {
			m.setupScroll = maxScroll
		}
	}
	return m, nil
}

func (m gitopsUIModel) updateEnforce(msg tea.KeyMsg) (gitopsUIModel, tea.Cmd) {
	if m.enforceLoading || m.enforceSaving || m.enforceDone || !m.enforcePrereqOK {
		return m, nil
	}
	switch msg.String() {
	case "up", "k":
		if m.enforceCursor > 0 {
			m.enforceCursor--
		}
	case "down", "j":
		if m.enforceCursor < 1 {
			m.enforceCursor++
		}
	case "enter", " ":
		m.enforceSaving = true
		return m, m.saveEnforceCmd(m.enforceCursor == 0)
	}
	return m, nil
}

func (m gitopsUIModel) updateHistory(msg tea.KeyMsg) (gitopsUIModel, tea.Cmd) {
	if m.historyLoading || m.historyRolling {
		return m, nil
	}
	total := len(m.historyRows)

	switch msg.String() {
	case "up", "k":
		if m.historyCursor > 0 {
			m.historyCursor--
		}
	case "down", "j":
		if m.historyCursor < total-1 {
			m.historyCursor++
		}
	case "g", "home":
		m.historyCursor = 0
	case "G", "end":
		m.historyCursor = max0(total - 1)
	case "r", "enter":
		if !m.historyRollDone && m.historyCursor < total {
			row := m.historyRows[m.historyCursor]
			m.historyRolling = true
			return m, m.rollbackCmd(m.historyAddon, row.ID)
		}
	}
	return m, nil
}

func (m gitopsUIModel) updateValues(msg tea.KeyMsg) (gitopsUIModel, tea.Cmd) {
	// Most keys handled by ExecProcess while editor is open; only done/error state
	// needs key handling here.
	return m, nil
}

// ── helpers ───────────────────────────────────────────────────────────────────

func (m gitopsUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m gitopsUIModel) visLines() int {
	h := m.height
	if h < 10 {
		h = 10
	}
	v := h - 5
	if v < 1 {
		v = 1
	}
	return v
}

// ── status view lines ─────────────────────────────────────────────────────────

func (m gitopsUIModel) handleValuesFetched(msg gitopsValuesFetchedMsg) (gitopsUIModel, tea.Cmd) {
	m.valuesLoading = false
	m.valuesAddon = msg.addon
	m.valuesContent = msg.content
	m.valuesGiteaSHA = msg.sha
	m.valuesErr = msg.err
	if msg.err != nil {
		return m, nil
	}
	tmpFile, err := os.CreateTemp("", "proxkube-values-*.yaml")
	if err != nil {
		m.valuesErr = err
		return m, nil
	}
	if _, err := tmpFile.WriteString(msg.content); err != nil {
		tmpFile.Close()
		m.valuesErr = err
		return m, nil
	}
	tmpFile.Close()
	m.valuesTempPath = tmpFile.Name()
	origContent := msg.content
	origSHA := msg.sha
	tmpPath := tmpFile.Name()
	editor := strings.TrimSpace(os.Getenv("EDITOR"))
	if editor == "" {
		editor = "nano"
	}
	editorCmd := exec.Command(editor, tmpPath)
	return m, tea.ExecProcess(editorCmd, func(err error) tea.Msg {
		defer os.Remove(tmpPath)
		if err != nil {
			return gitopsValuesSavedMsg{err: fmt.Errorf("editor: %w", err)}
		}
		b, readErr := os.ReadFile(tmpPath)
		if readErr != nil {
			return gitopsValuesSavedMsg{err: readErr}
		}
		newContent := string(b)
		if strings.TrimSpace(newContent) == strings.TrimSpace(origContent) {
			return gitopsValuesSavedMsg{err: nil}
		}
		return gitopsEditorReturnMsg{newContent: newContent, sha: origSHA}
	})
}

func (m gitopsUIModel) handleStatusLoaded(msg gitopsStatusLoadedMsg) gitopsUIModel {
	m.statusLoading = false
	m.statusRows = msg.rows
	m.statusErr = msg.err
	m.statusScroll = 0
	if m.statusCursor >= len(m.statusRows) {
		m.statusCursor = max0(len(m.statusRows) - 1)
	}
	return m
}

func (m gitopsUIModel) handleEnforcePrereq(msg gitopsEnforcePrereqMsg) gitopsUIModel {
	m.enforceLoading = false
	m.enforcePrereqOK = msg.ok
	m.enforcePrereqErr = msg.err
	if !m.enforcePrereqOK {
		m.enforceCursor = 1
	}
	return m
}

func (m gitopsUIModel) handleEnforceSaved(msg gitopsEnforceSavedMsg) gitopsUIModel {
	m.enforceSaving = false
	m.enforceDone = true
	switch {
	case msg.err != nil:
		m.enforceResult = "✗  " + msg.err.Error()
	case m.enforceCursor == 0:
		m.enforceResult = "✓  GITOPS_ENFORCE=true saved"
	default:
		m.enforceResult = "✓  GITOPS_ENFORCE=false saved"
	}
	return m
}

func (m gitopsUIModel) handleSyncRowDone(msg gitopsSyncRowDoneMsg) (gitopsUIModel, tea.Cmd) {
	m.syncingApp = ""
	if m.syncDoneApps == nil {
		m.syncDoneApps = map[string]string{}
	}
	if msg.err != nil {
		m.syncDoneApps[msg.appName] = msg.err.Error()
		m.statusMsg = hlFailSt.Render("✗ sync " + msg.appName + ": " + msg.err.Error())
	} else {
		m.syncDoneApps[msg.appName] = ""
		m.statusMsg = hlOKSt.Render("✓ sync triggered: " + msg.appName)
	}
	m.statusLoading = true
	return m, m.loadStatusCmd()
}

func (m gitopsUIModel) handleSyncAllDone(msg gitopsSyncAllDoneMsg) (gitopsUIModel, tea.Cmd) {
	m.syncingApp = ""
	if msg.err != nil {
		m.statusMsg = hlFailSt.Render(fmt.Sprintf("✗ sync all: %v", msg.err))
	} else {
		m.statusMsg = hlOKSt.Render(fmt.Sprintf("✓ triggered sync for %d apps", msg.count))
	}
	m.statusLoading = true
	return m, m.loadStatusCmd()
}
