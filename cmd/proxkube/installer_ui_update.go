package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// installer_ui_update.go — tea.Model Update dispatch.

// ── Update ────────────────────────────────────────────────────────────────────

func (m installerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = v.Width
		m.height = v.Height

	case tea.KeyMsg:
		return m.handleKey(v)

	case tickMsg:
		m.spinnerFrame++ // unbounded; callers apply % len(spinnerFrames)
		if m.done {
			const maxReveal = 14 // logo lines (6) + text rows below
			if m.celebrationReveal < maxReveal {
				m.celebrationReveal++
			}
		}
		return m, tea.Tick(100*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })

	case headerMsg:
		m.startedAt = time.Now()
		m.configPath = v.configPath

	case stepStartMsg:
		m.currentStep = v.idx - 1
		if m.currentStep >= 0 && m.currentStep < len(m.steps) {
			m.steps[m.currentStep].Status = "running"
		}
		m = m.pushEvent(fmt.Sprintf("▶  [%d/%d] %s  (timeout %s)", v.idx, v.total, v.name, v.timeout.Round(time.Second)))

	case stepEventMsg:
		m = m.pushEvent(string(v))

	case stepDoneMsg:
		m = m.applyStepDone(v)

	case stepFailedMsg:
		m = m.applyStepFailed(v)

	case doneMsg:
		m.done = true
		m.statePath = v.statePath
		m.kubeconfigPath = v.kubeconfigPath
		m = m.pushEvent("🎉  cluster install complete!")
	}

	return m, nil
}

func (m installerModel) handleKey(v tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.done {
		// Any key dismisses the celebration screen.
		return m, tea.Quit
	}
	switch v.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "up", "k":
		if m.eventOffset > 0 {
			m.eventOffset--
			m.userScrolled = true
		}
	case "down", "j":
		m.eventOffset++
		m.userScrolled = true
	case "G":
		// jump to bottom
		m.eventOffset = len(m.events)
		m.userScrolled = false
	}
	return m, nil
}

func (m installerModel) applyStepDone(v stepDoneMsg) installerModel {
	for i := range m.steps {
		if m.steps[i].Name == v.name {
			m.steps[i].Status = "done"
			m.steps[i].Elapsed = v.elapsed
			break
		}
	}
	return m.pushEvent(fmt.Sprintf("✓  %s  (%s)", v.name, v.elapsed.Round(time.Millisecond)))
}

func (m installerModel) applyStepFailed(v stepFailedMsg) installerModel {
	for i := range m.steps {
		if m.steps[i].Name == v.name {
			m.steps[i].Status = "failed"
			m.steps[i].Elapsed = v.elapsed
			break
		}
	}
	return m.pushEvent(fmt.Sprintf("✗  %s: %v", v.name, v.err))
}

func (m installerModel) pushEvent(msg string) installerModel {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return m
	}
	m.events = append(m.events, msg)
	if !m.userScrolled {
		m.eventOffset = len(m.events)
	}
	return m
}
