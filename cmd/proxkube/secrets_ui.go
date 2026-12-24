package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	secretspkg "github.com/MarcelSchindel/proxkube/internal/observability/secrets"
)

// ── type aliases ──────────────────────────────────────────────────────────────

type secretsSection = secretspkg.Section

// ── model ─────────────────────────────────────────────────────────────────────

type secretsSubState int

const (
	secretsLoading secretsSubState = iota
	secretsViewing
)

type secretsUIModel struct {
	cfg        runtimeConfig
	sub        secretsSubState
	width      int
	height     int
	spinFrame  int
	sections   []secretsSection
	savedPath  string
	scroll     int
	err        error
	backToMenu bool
}

func newSecretsUIModel(cfg runtimeConfig) secretsUIModel {
	return secretsUIModel{cfg: cfg, sub: secretsLoading}
}

// ── message ───────────────────────────────────────────────────────────────────

type secretsDataMsg struct {
	sections  []secretsSection
	savedPath string
	err       error
}

// ── command ───────────────────────────────────────────────────────────────────

func (m secretsUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		result, err := buildSecrets(cfg)
		return secretsDataMsg{sections: result.Sections, savedPath: result.SavedPath, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m secretsUIModel) update(msg tea.Msg) (secretsUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case menuTickMsg:
		m.spinFrame++
	case secretsDataMsg:
		m.sections = msg.sections
		m.savedPath = msg.savedPath
		m.err = msg.err
		m.sub = secretsViewing
		m.scroll = 0
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc", "backspace":
			m.backToMenu = true
			return m, nil
		}
		if m.sub == secretsLoading {
			return m, nil
		}
		if msg.String() == "r" {
			m.sub = secretsLoading
			m.scroll = 0
			return m, m.loadCmd()
		}
		lines := m.buildLines(m.innerWidth())
		m.scroll = applyScrollKey(msg.String(), m.scroll, len(lines), m.visLines())
	}
	return m, nil
}

// ── helpers ───────────────────────────────────────────────────────────────────

func (m secretsUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m secretsUIModel) visLines() int {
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

// ── build lines ───────────────────────────────────────────────────────────────

func (m secretsUIModel) buildLines(inner int) []string {
	var lines []string
	div := hlDivSt.Render(strings.Repeat("─", inner))

	lines = append(lines, "")
	lines = append(lines, "  "+hlTitleSt.Render("Cluster Secrets")+"  "+hlMutedSt.Render(m.cfg.ClusterName))
	lines = append(lines, "  "+div)

	if m.err != nil {
		lines = append(lines, "")
		lines = append(lines, "  "+hlFailSt.Render("✗  "+m.err.Error()))
		lines = append(lines, "")
		return lines
	}

	if len(m.sections) == 0 {
		lines = append(lines, "")
		lines = append(lines, "  "+hlMutedSt.Render("No secrets found — install some addons first."))
		lines = append(lines, "")
		return lines
	}

	const keyW = 16

	for _, sec := range m.sections {
		lines = append(lines, "")
		lines = append(lines, "  "+hlSectSt.Render(sec.Title))

		for _, row := range sec.Rows {
			if row.Key == "" && row.Value == "" {
				lines = append(lines, "")
				continue
			}

			keyPadded := fmt.Sprintf("%-*s", keyW, row.Key)
			isSensitive := strings.Contains(strings.ToLower(row.Key), "password") ||
				strings.Contains(strings.ToLower(row.Key), "token") ||
				strings.Contains(strings.ToLower(row.Key), "secret")
			var valRendered string
			switch {
			case isSensitive:
				valRendered = hlWarnSt.Render(row.Value)
			case row.IsCmd:
				valRendered = hlMutedSt.Render(row.Value)
			default:
				valRendered = hlValSt.Render(row.Value)
			}
			lines = append(lines, "    "+hlLblSt.Render(keyPadded)+"  "+valRendered)
		}
	}

	lines = append(lines, "")
	lines = append(lines, "  "+hlMutedSt.Render("Saved: "+m.savedPath))
	lines = append(lines, "")
	return lines
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m secretsUIModel) view() string {
	h := m.height
	if h < 10 {
		h = 10
	}

	if m.sub == secretsLoading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])
		var sb strings.Builder
		for i := 0; i < h/2-1; i++ {
			sb.WriteByte('\n')
		}
		sb.WriteString("  " + spin + "  " + hlLblSt.Render("Fetching cluster secrets…"))
		return sb.String()
	}

	inner := m.innerWidth()
	lines := m.buildLines(inner)
	total := len(lines)
	vis := m.visLines()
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

	var sb strings.Builder
	sb.WriteByte('\n')
	for _, line := range lines[scroll:end] {
		sb.WriteString(line + "\n")
	}
	for i := end - scroll; i < vis; i++ {
		sb.WriteByte('\n')
	}

	scrollInfo := hlMutedSt.Render(fmt.Sprintf("[%d/%d]", scroll+1, total))
	hint := hlHintSt.Render("↑↓ / j k  scroll    g G  top/end    PgUp PgDn    r  refresh    esc  back")
	hintGap := inner - visW(hint) - visW(scrollInfo) + 2
	if hintGap < 1 {
		hintGap = 1
	}
	sb.WriteString("\n")
	sb.WriteString("  " + hint + strings.Repeat(" ", hintGap) + scrollInfo + "\n")
	return sb.String()
}
