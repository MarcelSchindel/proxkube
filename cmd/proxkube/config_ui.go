package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ─── text input ───────────────────────────────────────────────────────────────

type textInput struct {
	runes  []rune
	cursor int
}

func newTextInput(initial string) textInput {
	r := []rune(initial)
	return textInput{runes: r, cursor: len(r)}
}

func (t *textInput) insert(r rune) {
	t.runes = append(t.runes[:t.cursor], append([]rune{r}, t.runes[t.cursor:]...)...)
	t.cursor++
}

func (t *textInput) backspace() {
	if t.cursor > 0 {
		t.runes = append(t.runes[:t.cursor-1], t.runes[t.cursor:]...)
		t.cursor--
	}
}

func (t *textInput) deleteForward() {
	if t.cursor < len(t.runes) {
		t.runes = append(t.runes[:t.cursor], t.runes[t.cursor+1:]...)
	}
}

func (t *textInput) moveLeft() {
	if t.cursor > 0 {
		t.cursor--
	}
}
func (t *textInput) moveRight() {
	if t.cursor < len(t.runes) {
		t.cursor++
	}
}
func (t *textInput) home() { t.cursor = 0 }
func (t *textInput) end()  { t.cursor = len(t.runes) }

func (t *textInput) deleteWordBack() {
	// skip trailing spaces then delete a word
	for t.cursor > 0 && t.runes[t.cursor-1] == ' ' {
		t.backspace()
	}
	for t.cursor > 0 && t.runes[t.cursor-1] != ' ' {
		t.backspace()
	}
}

func (t *textInput) clear() {
	t.runes = t.runes[:0]
	t.cursor = 0
}

func (t textInput) value() string { return string(t.runes) }

// rendered returns the display string with a visible cursor block.
func (t textInput) rendered(maxW int) string {
	v := t.value()
	cur := t.cursor
	// Clamp visible window if value is wider than field.
	start := 0
	if cur > maxW-1 {
		start = cur - maxW + 1
	}
	var sb strings.Builder
	runes := []rune(v)
	for i := start; i < len(runes) && sb.Len() < maxW; i++ {
		if i == cur {
			sb.WriteString(cfgCursorStyle.Render(string(runes[i])))
		} else {
			sb.WriteRune(runes[i])
		}
	}
	if cur >= len(runes) {
		sb.WriteString(cfgCursorStyle.Render(" "))
	}
	return sb.String()
}

// ─── flat list item ───────────────────────────────────────────────────────────

type cfgItem struct {
	isHeader bool
	header   string
	field    cfgFieldDef
	unknown  bool // true = key exists in .env but not in schema
}

// ─── states ───────────────────────────────────────────────────────────────────

type cfgUIState int

const (
	cfgStateList cfgUIState = iota
	cfgStateEdit
)

// ─── model ────────────────────────────────────────────────────────────────────

type configUIModel struct {
	cfgPath    string
	state      cfgUIState
	width      int
	height     int
	backToMenu bool

	items  []cfgItem
	values map[string]string // live working copy
	dirty  map[string]bool   // keys that have been changed

	cursor int
	scroll int

	// edit state
	editIdx   int // index into items for the field being edited
	editInput textInput
	showPass  bool // toggle password visibility
	editErr   string

	// select state: option cursor
	selectCursor int

	// status bar
	saveMsg string // "" or "Saved." or "Error: ..."
}

func newConfigUIModel(cfg runtimeConfig, cfgPath string) configUIModel {
	m := configUIModel{
		cfgPath: cfgPath,
		values:  map[string]string{},
		dirty:   map[string]bool{},
	}

	// Copy all env values into working map.
	if cfg.RawEnv != nil {
		for k, v := range cfg.RawEnv {
			m.values[k] = v
		}
	}

	// Build flat item list.
	known := knownKeys()
	for _, g := range configGroups {
		m.items = append(m.items, cfgItem{isHeader: true, header: g.Title})
		for _, f := range g.Fields {
			m.items = append(m.items, cfgItem{field: f})
		}
	}

	// Append unknown keys from the env under an "Other" group.
	var extras []cfgItem
	for k := range m.values {
		if !known[k] {
			extras = append(extras, cfgItem{
				field:   cfgFieldDef{Key: k, Type: cfgString, Label: k},
				unknown: true,
			})
		}
	}
	if len(extras) > 0 {
		m.items = append(m.items, cfgItem{isHeader: true, header: "OTHER"})
		m.items = append(m.items, extras...)
	}

	// Start cursor on first non-header item.
	m.cursor = m.nextField(0)
	return m
}

// nextField returns the index of the next non-header item at or after i.
func (m configUIModel) nextField(i int) int {
	for i < len(m.items) && m.items[i].isHeader {
		i++
	}
	if i >= len(m.items) {
		return 0
	}
	return i
}

// prevField returns the index of the previous non-header item at or before i.
func (m configUIModel) prevField(i int) int {
	i--
	for i >= 0 && m.items[i].isHeader {
		i--
	}
	if i < 0 {
		return m.nextField(0)
	}
	return i
}

// ─── update ───────────────────────────────────────────────────────────────────

func (m configUIModel) update(msg tea.Msg) (configUIModel, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		m.saveMsg = ""
		m.editErr = ""
		switch m.state {
		case cfgStateList:
			return m.updateList(key)
		case cfgStateEdit:
			return m.updateEdit(key)
		}
	}
	return m, nil
}

func (m configUIModel) updateList(msg tea.KeyMsg) (configUIModel, tea.Cmd) {
	vis := m.visLines()
	n := len(m.items)

	switch msg.String() {
	case "ctrl+c", "q", "esc":
		m.backToMenu = true
	case "up", "k":
		m.cursor = m.prevField(m.cursor)
		if m.cursor < m.scroll {
			m.scroll = m.cursor
		}
	case "down", "j":
		m = m.listScrollDown(vis)
	case "pgup":
		for i := 0; i < vis; i++ {
			m.cursor = m.prevField(m.cursor)
		}
		if m.cursor < m.scroll {
			m.scroll = m.cursor
		}
	case "pgdown":
		for i := 0; i < vis; i++ {
			m = m.listScrollDown(vis)
		}
	case "g", "home":
		m.cursor = m.nextField(0)
		m.scroll = 0
	case "G", "end":
		m.cursor = m.prevField(n)
		m.scroll = max0(n - vis)
	case "s", "ctrl+s":
		m.saveMsg = m.saveToFile()
	case "enter", " ":
		m = m.listActivate()
	}
	return m, nil
}

func (m configUIModel) listScrollDown(vis int) configUIModel {
	next := m.nextFieldAfter(m.cursor)
	if next != m.cursor {
		m.cursor = next
	}
	if m.cursor >= m.scroll+vis {
		m.scroll = m.cursor - vis + 1
	}
	return m
}

func (m configUIModel) listActivate() configUIModel {
	n := len(m.items)
	if m.cursor >= n || m.items[m.cursor].isHeader {
		return m
	}
	item := m.items[m.cursor]
	f := item.field
	switch f.Type {
	case cfgBool:
		cur := strings.EqualFold(strings.TrimSpace(m.values[f.Key]), "true")
		if cur {
			m.values[f.Key] = "false"
		} else {
			m.values[f.Key] = "true"
		}
		m.dirty[f.Key] = true
	case cfgSelect:
		m.editIdx = m.cursor
		m.state = cfgStateEdit
		cur := m.values[f.Key]
		m.selectCursor = 0
		for i, o := range f.Options {
			if o == cur {
				m.selectCursor = i
				break
			}
		}
	default:
		m.editIdx = m.cursor
		m.editInput = newTextInput(m.values[f.Key])
		m.showPass = false
		m.state = cfgStateEdit
	}
	return m
}

func (m configUIModel) nextFieldAfter(i int) int {
	i++
	for i < len(m.items) && m.items[i].isHeader {
		i++
	}
	if i >= len(m.items) {
		return m.cursor // at end, don't move
	}
	return i
}

func (m configUIModel) updateEdit(msg tea.KeyMsg) (configUIModel, tea.Cmd) {
	item := m.items[m.editIdx]
	f := item.field

	if f.Type == cfgSelect {
		return m.updateSelect(msg)
	}

	switch msg.String() {
	case "ctrl+c", "esc":
		m.state = cfgStateList
	case "enter":
		m.values[f.Key] = m.editInput.value()
		m.dirty[f.Key] = true
		m.state = cfgStateList
	case "ctrl+s":
		m.values[f.Key] = m.editInput.value()
		m.dirty[f.Key] = true
		m.saveMsg = m.saveToFile()
		m.state = cfgStateList
	case "tab":
		m.showPass = !m.showPass
	case "left":
		m.editInput.moveLeft()
	case "right":
		m.editInput.moveRight()
	case "home", "ctrl+a":
		m.editInput.home()
	case "end", "ctrl+e":
		m.editInput.end()
	case "backspace", "ctrl+h":
		m.editInput.backspace()
	case "delete", "ctrl+d":
		m.editInput.deleteForward()
	case "ctrl+u":
		m.editInput.clear()
	case "ctrl+w":
		m.editInput.deleteWordBack()
	default:
		// Insert printable rune.
		for _, r := range msg.Runes {
			if unicode.IsPrint(r) {
				m.editInput.insert(r)
			}
		}
	}
	return m, nil
}

func (m configUIModel) updateSelect(msg tea.KeyMsg) (configUIModel, tea.Cmd) {
	item := m.items[m.editIdx]
	f := item.field
	n := len(f.Options)
	switch msg.String() {
	case "ctrl+c", "esc", "q":
		m.state = cfgStateList
	case "up", "k":
		if m.selectCursor > 0 {
			m.selectCursor--
		}
	case "down", "j":
		if m.selectCursor < n-1 {
			m.selectCursor++
		}
	case "enter", " ":
		m.values[f.Key] = f.Options[m.selectCursor]
		m.dirty[f.Key] = true
		m.state = cfgStateList
	}
	return m, nil
}

// saveToFile writes all dirty values back to cfgPath.
func (m *configUIModel) saveToFile() string {
	if m.cfgPath == "" {
		return "Error: no config file path (run proxkube --config <file>)"
	}
	for k, v := range m.values {
		if !m.dirty[k] {
			continue
		}
		if err := upsertEnvValue(m.cfgPath, k, v); err != nil {
			return "Error: " + err.Error()
		}
	}
	m.dirty = map[string]bool{}
	return "Saved to " + m.cfgPath
}

// ─── styles ───────────────────────────────────────────────────────────────────

var (
	cfgHdrStyle     = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	cfgSectionStyle = lipgloss.NewStyle().Foreground(tui.ColorHint).Bold(true)
	cfgLabelStyle   = lipgloss.NewStyle().Foreground(tui.ColorTextSoft)
	cfgValueStyle   = lipgloss.NewStyle().Foreground(tui.ColorSuccess)
	cfgEmptyStyle   = lipgloss.NewStyle().Foreground(tui.ColorDisabled)
	cfgCursorStyle  = lipgloss.NewStyle().Background(tui.ColorAccent).Foreground(lipgloss.Color("#0f172a"))
	cfgSelectedRow  = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	cfgDimStyle     = lipgloss.NewStyle().Foreground(tui.ColorDim)
	cfgBoolOnStyle  = lipgloss.NewStyle().Foreground(tui.ColorSuccess).Bold(true)
	cfgBoolOffStyle = lipgloss.NewStyle().Foreground(tui.ColorDim)
	cfgDirtyStyle   = lipgloss.NewStyle().Foreground(tui.ColorWarn)
	cfgErrStyle     = lipgloss.NewStyle().Foreground(tui.ColorDanger)
	cfgSaveStyle    = lipgloss.NewStyle().Foreground(tui.ColorSuccess)
	cfgHintStyle    = lipgloss.NewStyle().Foreground(tui.ColorHint)
	cfgBorderStyle  = lipgloss.NewStyle().Foreground(tui.ColorBorder)
	cfgDescStyle    = lipgloss.NewStyle().Foreground(tui.ColorDim)
	cfgPassStyle    = lipgloss.NewStyle().Foreground(tui.ColorDisabled)
)

// ─── view ─────────────────────────────────────────────────────────────────────

func (m configUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	h := m.height
	if h < 16 {
		h = 16
	}
	switch m.state {
	case cfgStateList:
		return m.viewList(w, h)
	case cfgStateEdit:
		return m.viewEdit(w, h)
	default:
		return ""
	}
}

func (m configUIModel) visLines() int {
	v := m.height - 5
	if v < 4 {
		v = 4
	}
	return v
}

func (m configUIModel) viewList(w, h int) string {
	const labelW = 28
	const valueW = 32

	dirtyCount := len(m.dirty)
	title := cfgHdrStyle.Render("Config Editor")
	var statusStr string
	switch {
	case dirtyCount > 0:
		statusStr = cfgDirtyStyle.Render(fmt.Sprintf("● %d unsaved change(s)  s=save", dirtyCount))
	case m.saveMsg != "":
		if strings.HasPrefix(m.saveMsg, "Error") {
			statusStr = cfgErrStyle.Render(m.saveMsg)
		} else {
			statusStr = cfgSaveStyle.Render(m.saveMsg)
		}
	case m.cfgPath != "":
		statusStr = cfgDimStyle.Render(m.cfgPath)
	}
	hgap := w - visW(title) - visW(statusStr) - 2
	if hgap < 1 {
		hgap = 1
	}
	header := " " + title + strings.Repeat(" ", hgap) + statusStr
	divider := cfgBorderStyle.Render(" " + strings.Repeat("─", w-2))

	vis := m.visLines()
	// Clamp scroll.
	if m.scroll > len(m.items)-vis && len(m.items) > vis {
		m.scroll = len(m.items) - vis
	}
	if m.scroll < 0 {
		m.scroll = 0
	}
	start := m.scroll
	end := start + vis
	if end > len(m.items) {
		end = len(m.items)
	}

	var sb strings.Builder
	sb.WriteString(header + "\n")
	sb.WriteString(divider + "\n")

	for i := start; i < end; i++ {
		item := m.items[i]
		isCursor := i == m.cursor
		if item.isHeader {
			sb.WriteString("\n " + cfgSectionStyle.Render("▸ "+item.header) + "\n")
			continue
		}
		sb.WriteString(m.renderListRow(item, isCursor, labelW, valueW) + "\n")
	}

	// fill remaining space
	for i := end - start; i < vis; i++ {
		sb.WriteByte('\n')
	}

	// hint bar
	var hint string
	if len(m.dirty) > 0 {
		hint = cfgHintStyle.Render("↑↓ navigate    enter edit/toggle    s save    esc back")
	} else {
		hint = cfgHintStyle.Render("↑↓ navigate    enter edit/toggle    esc back")
	}
	scrollStr := ""
	if len(m.items) > vis && len(m.items) > 0 {
		pct := 100 * m.cursor / len(m.items)
		scrollStr = "  " + cfgDimStyle.Render(fmt.Sprintf("[%d%%]", pct))
	}
	sb.WriteString(divider + "\n")
	sb.WriteString(" " + hint + scrollStr + "\n")

	return sb.String()
}

func (m configUIModel) renderListRow(item cfgItem, isCursor bool, labelW, valueW int) string {
	f := item.field
	val := m.values[f.Key]
	isDirty := m.dirty[f.Key]

	arrow := "  "
	if isCursor {
		arrow = cfgSelectedRow.Render("▶ ")
	}

	label := f.Label
	if len(label) > labelW-1 {
		label = label[:labelW-2] + "…"
	}
	var labelSt string
	if isCursor {
		labelSt = cfgSelectedRow.Render(fmt.Sprintf("%-*s", labelW, label))
	} else {
		labelSt = cfgLabelStyle.Render(fmt.Sprintf("%-*s", labelW, label))
	}

	dirtyMark := " "
	if isDirty {
		dirtyMark = cfgDirtyStyle.Render("●")
	}

	valueSt := m.renderFieldValue(f, val, valueW)
	return " " + arrow + dirtyMark + " " + labelSt + "  " + valueSt
}

func (m configUIModel) renderFieldValue(f cfgFieldDef, val string, valueW int) string {
	switch f.Type {
	case cfgBool:
		if strings.EqualFold(strings.TrimSpace(val), "true") {
			return cfgBoolOnStyle.Render("[ON ]")
		}
		return cfgBoolOffStyle.Render("[OFF]")
	case cfgPassword:
		if val == "" {
			return cfgEmptyStyle.Render("(not set)")
		}
		return cfgPassStyle.Render(strings.Repeat("•", min8(len(val), 16)))
	case cfgSelect:
		if val == "" {
			return cfgEmptyStyle.Render("(not set)")
		}
		return cfgValueStyle.Render(val)
	default:
		if val == "" {
			return cfgEmptyStyle.Render("(not set)")
		}
		display := val
		if len([]rune(display)) > valueW {
			display = string([]rune(display)[:valueW-1]) + "…"
		}
		return cfgValueStyle.Render(display)
	}
}

func (m configUIModel) viewEdit(w, h int) string {
	item := m.items[m.editIdx]
	f := item.field

	if f.Type == cfgSelect {
		return m.viewSelect(w, h)
	}

	panelW := 60
	if w < panelW+8 {
		panelW = w - 8
	}
	margin := strings.Repeat(" ", (w-panelW)/2)

	topPad := h/2 - 6
	if topPad < 1 {
		topPad = 1
	}

	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}

	// title
	sb.WriteString(margin + cfgHdrStyle.Render(f.Label) + "\n")
	if f.Key != f.Label {
		sb.WriteString(margin + cfgDimStyle.Render(f.Key) + "\n")
	}
	sb.WriteString(margin + cfgBorderStyle.Render(strings.Repeat("─", panelW)) + "\n\n")

	// description
	if f.Desc != "" {
		sb.WriteString(margin + cfgDescStyle.Render(f.Desc) + "\n\n")
	}

	// input field box
	inputW := panelW - 4
	var displayVal string
	if f.Type == cfgPassword && !m.showPass {
		v := m.editInput.value()
		masked := strings.Repeat("•", len([]rune(v)))
		// show cursor at correct position
		cur := m.editInput.cursor
		if cur >= len([]rune(v)) {
			displayVal = cfgPassStyle.Render(masked) + cfgCursorStyle.Render(" ")
		} else {
			displayVal = cfgPassStyle.Render(masked[:cur]) +
				cfgCursorStyle.Render(string([]rune(masked)[cur])) +
				cfgPassStyle.Render(masked[cur+1:])
		}
	} else {
		displayVal = cfgValueStyle.Render("") + m.editInput.rendered(inputW)
	}

	inputBox := cfgBorderStyle.Render("  ") + displayVal
	sb.WriteString(margin + inputBox + "\n\n")

	if f.Type == cfgPassword {
		tabHint := "tab: show/hide"
		if m.showPass {
			tabHint = "tab: hide"
		}
		sb.WriteString(margin + cfgDimStyle.Render(tabHint) + "\n\n")
	}

	sb.WriteString(margin + cfgBorderStyle.Render(strings.Repeat("─", panelW)) + "\n\n")
	sb.WriteString(margin + cfgHintStyle.Render("enter confirm    ctrl+s confirm+save    esc cancel    ctrl+u clear") + "\n")

	return sb.String()
}

func (m configUIModel) viewSelect(w, h int) string {
	item := m.items[m.editIdx]
	f := item.field

	panelW := 40
	if w < panelW+8 {
		panelW = w - 8
	}
	margin := strings.Repeat(" ", (w-panelW)/2)

	topPad := h/2 - len(f.Options) - 5
	if topPad < 1 {
		topPad = 1
	}

	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}

	sb.WriteString(margin + cfgHdrStyle.Render(f.Label) + "\n")
	if f.Desc != "" {
		sb.WriteString(margin + cfgDescStyle.Render(f.Desc) + "\n")
	}
	sb.WriteString(margin + cfgBorderStyle.Render(strings.Repeat("─", panelW)) + "\n\n")

	for i, opt := range f.Options {
		isCursor := i == m.selectCursor
		var line string
		if isCursor {
			line = cfgSelectedRow.Render("▶  " + opt)
		} else {
			line = cfgLabelStyle.Render("   " + opt)
		}
		sb.WriteString(margin + line + "\n")
	}

	sb.WriteString("\n" + margin + cfgHintStyle.Render("↑↓ navigate    enter select    esc cancel") + "\n")
	return sb.String()
}

func min8(a, b int) int {
	if a < b {
		return a
	}
	return b
}
