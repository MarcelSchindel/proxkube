package main

// addon_ui_update.go — message dispatch + per-substate updates.

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
)

// ─── update ───────────────────────────────────────────────────────────────────

func (a addonUIModel) update(msg tea.Msg) (addonUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case addonListResultMsg:
		a.loadErr = msg.err
		a.rows = msg.rows
		a.sub = addonSubList
		// keep cursor in bounds after refresh
		if a.cursor >= len(a.rows) {
			a.cursor = max0(len(a.rows) - 1)
		}
		a.checkingVersions = true
		return a, fetchVersionsCmd(a.rows)

	case addonVersionsMsg:
		a.checkingVersions = false
		for i, row := range a.rows {
			if v, ok := msg.versions[row.Name]; ok {
				a.rows[i].LatestVersion = v
			}
		}
		return a, nil

	case addonOpResultMsg:
		a.outTitle = msg.title
		a.outLines = msg.lines
		a.outScroll = 0
		a.outErr = msg.err
		a.sub = addonSubOutput
		return a, nil

	case addonLiveLineMsg:
		a.liveLines = append(a.liveLines, string(msg))
		return a, a.streamReader // chain: read next line

	case addonStreamDoneMsg:
		a.streamReader = nil
		a.liveLines = nil
		a.outTitle = msg.title
		a.outLines = msg.lines
		a.outScroll = max0(len(msg.lines) - a.outVisLines())
		a.outErr = msg.err
		a.sub = addonSubOutput
		return a, nil

	case tea.KeyMsg:
		switch a.sub {
		case addonSubList:
			return a.updateList(msg)
		case addonSubActions:
			return a.updateActions(msg)
		case addonSubDepCheck:
			return a.updateDepCheck(msg)
		case addonSubConfirm:
			return a.updateConfirm(msg)
		case addonSubOutput:
			return a.updateOutput(msg)
		}
	}
	return a, nil
}

func (a addonUIModel) updateList(msg tea.KeyMsg) (addonUIModel, tea.Cmd) {
	n := len(a.rows)
	vis := a.listVisLines()
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		a.backToMenu = true
	case "up", "k":
		a = a.listMoveCursor(-1, vis)
	case "down", "j":
		a = a.listMoveCursor(1, vis)
	case "R", "ctrl+r":
		a.sub = addonSubLoading
		a.rows = nil
		a.loadErr = nil
		return a, a.loadCmd()
	case "enter", " ":
		return a.listSelectRow(n)
	}
	return a, nil
}

// listMoveCursor moves cursor by delta, clamped to [0, n-1], and adjusts scroll.
func (a addonUIModel) listMoveCursor(delta, vis int) addonUIModel {
	n := len(a.rows)
	next := a.cursor + delta
	if next < 0 || next >= n {
		return a
	}
	a.cursor = next
	if a.cursor < a.scroll {
		a.scroll = a.cursor
	}
	if a.cursor >= a.scroll+vis {
		a.scroll = a.cursor - vis + 1
	}
	return a
}

// listSelectRow handles enter/space on the list: opens the action menu for the selected row.
func (a addonUIModel) listSelectRow(n int) (addonUIModel, tea.Cmd) {
	if n == 0 || a.loadErr != nil || isGitopsEnforced(a.cfg) {
		return a, nil
	}
	a.selectedIdx = a.cursor
	row := a.rows[a.cursor]
	a.actionCursor = 0
	switch row.Status {
	case "installed":
		a.actionItems = []string{"Upgrade", "Show values", "Remove"}
		if isExposableAddon(row.Name) {
			cur := resolveAddonExposure(a.cfg, row.Name)
			if cur == exposureTailnet {
				a.actionItems = append(a.actionItems, "Expose: public")
			} else {
				a.actionItems = append(a.actionItems, "Expose: tailnet")
			}
		}
		a.actionItems = append(a.actionItems, "Cancel")
		a.sub = addonSubActions
	case "not installed":
		a.actionItems = []string{"Install", "Show values", "Cancel"}
		a.sub = addonSubActions
	}
	return a, nil
}

func (a addonUIModel) updateActions(msg tea.KeyMsg) (addonUIModel, tea.Cmd) {
	n := len(a.actionItems)
	switch msg.String() {
	case "ctrl+c", "esc", "q":
		a.sub = addonSubList
	case "up", "k":
		if a.actionCursor > 0 {
			a.actionCursor--
		}
	case "down", "j":
		if a.actionCursor < n-1 {
			a.actionCursor++
		}
	case "enter", " ":
		return a.actionSelect()
	}
	return a, nil
}

// actionSelect dispatches the currently highlighted action item.
func (a addonUIModel) actionSelect() (addonUIModel, tea.Cmd) {
	item := a.actionItems[a.actionCursor]
	row := a.rows[a.selectedIdx]
	switch item {
	case "Cancel":
		a.sub = addonSubList
	case "Install":
		return a.actionInstall(row)
	case "Upgrade":
		return a.actionUpgrade(row)
	case "Show values":
		return a.actionShowValues(row)
	case "Expose: public", "Expose: tailnet":
		return a.actionExpose(row, item)
	case "Remove":
		return a.actionRemove(row)
	}
	return a, nil
}

func (a addonUIModel) actionInstall(row addonRow) (addonUIModel, tea.Cmd) {
	hard, warn := checkAddonDeps(a.cfg, row.Name)
	if len(hard) > 0 || len(warn) > 0 {
		a.depHard = hard
		a.depWarn = warn
		a.depCursor = 1 // default: "Back" (safer)
		if len(hard) == 0 {
			a.depCursor = 0 // warn-only: default "Install anyway"
		}
		a.sub = addonSubDepCheck
		return a, nil
	}
	return a.startInstall(row.Name)
}

func (a addonUIModel) actionUpgrade(row addonRow) (addonUIModel, tea.Cmd) {
	name, cfg := row.Name, a.cfg
	a.runTitle = "Upgrading " + name
	a.liveLines = nil
	cmd := addonOpStreamCmd("Upgrade "+name, func() error {
		return runAddonUpgrade(cfg, name, true)
	})
	a.streamReader = cmd
	a.sub = addonSubRunning
	return a, cmd
}

// actionShowValues prints the Helm values (generated, own, deployed – secrets masked) into the output view.
func (a addonUIModel) actionShowValues(row addonRow) (addonUIModel, tea.Cmd) {
	name, cfg := row.Name, a.cfg
	a.runTitle = "Values of " + name
	a.liveLines = nil
	cmd := addonOpStreamCmd("Values "+name, func() error {
		r := buildAddonValuesReport(cfg, name)
		printAddonValuesReport(r)
		if r.Helm && r.OverridePath != "" {
			fmt.Printf("Edit your own values in: %s\n(applied on the next install/upgrade; check with: proxkube addon values %s)\n", r.OverridePath, name)
		}
		return nil
	})
	a.streamReader = cmd
	a.sub = addonSubRunning
	return a, cmd
}

func (a addonUIModel) actionExpose(row addonRow, item string) (addonUIModel, tea.Cmd) {
	mode := "public"
	if item == "Expose: tailnet" {
		mode = "tailnet"
	}
	name, cfg, cfgPath := row.Name, a.cfg, a.cfgPath
	a.runTitle = fmt.Sprintf("Switching %s exposure → %s", name, mode)
	a.liveLines = nil
	cmd := addonOpStreamCmd(fmt.Sprintf("Expose %s %s", name, mode), func() error {
		return runAddonExpose(cfg, cfgPath, name, mode, true)
	})
	a.streamReader = cmd
	a.sub = addonSubRunning
	return a, cmd
}

func (a addonUIModel) actionRemove(row addonRow) (addonUIModel, tea.Cmd) {
	if needsDangerConfirm(row.Name) {
		a.confirmCursor = 1 // default cursor on "Cancel"
		a.sub = addonSubConfirm
		return a, nil
	}
	name, cfg := row.Name, a.cfg
	a.runTitle = "Removing " + name
	a.liveLines = nil
	cmd := addonOpStreamCmd("Remove "+name, func() error {
		return runAddonRemoveNoConfirm(cfg, name)
	})
	a.streamReader = cmd
	a.sub = addonSubRunning
	return a, cmd
}

func (a addonUIModel) startInstall(name string) (addonUIModel, tea.Cmd) {
	cfg := a.cfg
	a.runTitle = "Installing " + name
	a.liveLines = nil
	cmd := addonOpStreamCmd("Install "+name, func() error {
		return runAddonInstall(cfg, name, true)
	})
	a.streamReader = cmd
	a.sub = addonSubRunning
	return a, cmd
}

func (a addonUIModel) updateDepCheck(msg tea.KeyMsg) (addonUIModel, tea.Cmd) {
	canProceed := len(a.depHard) == 0
	switch msg.String() {
	case "ctrl+c", "esc", "q":
		a.sub = addonSubActions
	case "up", "k":
		if a.depCursor > 0 {
			a.depCursor--
		}
	case "down", "j":
		if a.depCursor < 1 {
			a.depCursor++
		}
	case "enter", " ":
		if !canProceed || a.depCursor == 1 {
			// Back to actions
			a.sub = addonSubActions
			return a, nil
		}
		// "Install anyway" chosen — proceed despite warnings
		row := a.rows[a.selectedIdx]
		return a.startInstall(row.Name)
	}
	return a, nil
}

func (a addonUIModel) updateConfirm(msg tea.KeyMsg) (addonUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "q":
		a.sub = addonSubActions
	case "up", "k":
		if a.confirmCursor > 0 {
			a.confirmCursor--
		}
	case "down", "j":
		if a.confirmCursor < 1 {
			a.confirmCursor++
		}
	case "enter", " ":
		if a.confirmCursor == 0 { // "Yes, remove it"
			row := a.rows[a.selectedIdx]
			name := row.Name
			cfg := a.cfg
			a.runTitle = "Removing " + name
			a.liveLines = nil
			cmd := addonOpStreamCmd("Remove "+name, func() error {
				return runAddonRemoveNoConfirm(cfg, name)
			})
			a.streamReader = cmd
			a.sub = addonSubRunning
			return a, cmd
		}
		a.sub = addonSubActions
	}
	return a, nil
}

func (a addonUIModel) updateOutput(msg tea.KeyMsg) (addonUIModel, tea.Cmd) {
	vis := a.outVisLines()
	maxScroll := len(a.outLines) - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "ctrl+c", "esc", "q", "backspace":
		// Refresh list after any operation
		a.sub = addonSubLoading
		a.outLines = nil
		return a, a.loadCmd()
	case "up", "k":
		if a.outScroll > 0 {
			a.outScroll--
		}
	case "down", "j":
		if a.outScroll < maxScroll {
			a.outScroll++
		}
	case "g", "home":
		a.outScroll = 0
	case "G", "end":
		a.outScroll = maxScroll
	case "pgup":
		a.outScroll -= vis
		if a.outScroll < 0 {
			a.outScroll = 0
		}
	case "pgdown":
		a.outScroll += vis
		if a.outScroll > maxScroll {
			a.outScroll = maxScroll
		}
	}
	return a, nil
}

func (a addonUIModel) listVisLines() int {
	v := a.height - 6
	if v < 1 {
		v = 1
	}
	return v
}

func (a addonUIModel) outVisLines() int {
	v := a.height - 7
	if v < 1 {
		v = 1
	}
	return v
}
