package main

import (
	"image/color"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/mcpserver"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// tui_shell.go – the interactive interface: the frame, the way between the
// pages, and what happens to a page that is still working when it is left.

const tickInterval = 100 * time.Millisecond

type tickMsg time.Time

func tick() tea.Cmd {
	return tea.Tick(tickInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// running is a page that is open, or still works in the background.
type running struct {
	id     int
	name   string // action, see tui_catalog.go
	scr    screen
	parent int // page under it, 0: the section
}

type shell struct {
	cfg       runtimeConfig
	cfgPath   string
	cfgLoaded bool

	w, h, frame int
	section     int // entry of the bar at the left
	active      int // id of the page on top, 0: the section itself
	pages       []*running
	nextID      int

	hubAt    map[int]int // cursor of each section
	hubFrom  map[int]int
	over     overviewModel
	find     palette
	help     bool
	leave    bool // asks whether to quit although something runs
	toast    toastMsg
	toastEnd int

	claude mcpserver.Level // what Claude may do, see pages_claude.go

	first func() tea.Cmd // opens a page at the start
	onEnd func(error)    // hears how the last command ended
}

func newShell(cfg runtimeConfig, cfgPath string, cfgLoaded bool) *shell {
	s := &shell{cfg: cfg, cfgPath: cfgPath, cfgLoaded: cfgLoaded, hubAt: map[int]int{}, hubFrom: map[int]int{}}
	s.over = newOverview(cfg, cfgLoaded)
	s.initClaude()
	return s
}

func (s *shell) Init() tea.Cmd {
	cmds := []tea.Cmd{tick(), s.over.load()}
	if s.first != nil {
		cmds = append(cmds, s.first())
	}
	return tea.Batch(cmds...)
}

func (s *shell) find1(id int) *running {
	for _, p := range s.pages {
		if p.id == id {
			return p
		}
	}
	return nil
}

func (s *shell) busy() *running {
	for _, p := range s.pages {
		if p.scr.page().Busy != "" {
			return p
		}
	}
	return nil
}

// ── update ────────────────────────────────────────────────────────────────────

func (s *shell) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.w, s.h = msg.Width, msg.Height
		s.resize()
	case tickMsg:
		s.frame++
		for _, p := range s.pages {
			p.scr.base().spinFrame = s.frame
		}
		s.over.frame = s.frame
		return s, tea.Batch(tick(), s.over.maybeReload(), s.lookForClaude())
	case fromScreen:
		if p := s.find1(msg.id); p != nil {
			return s, s.send(p, msg.msg)
		}
	case openMsg:
		return s, s.push(msg.id, msg.make, s.active)
	case toastMsg:
		s.toast, s.toastEnd = msg, s.frame+40
	case configMsg:
		s.reloadConfig(msg.path)
		if s.claude > mcpserver.Off { // Claude looks at the cluster that is open here
			if err := allowClaude(s.claude, s.cfgPath); err != nil {
				return s, s.say(err.Error(), true)
			}
		}
	case languageMsg:
		ui.SetLanguage(msg.to)
		if p := s.find1(s.active); p != nil {
			return s, s.send(p, resumedMsg{})
		}
	case claudeMsg:
		return s, s.setClaude(msg.level)
	case overviewMsg:
		return s, s.news(s.over.got(msg))
	case tea.PasteMsg:
		return s, s.paste(msg.Content)
	case tea.MouseMsg:
		return s, s.mouse(msg)
	case tea.KeyPressMsg:
		return s, s.key(msg)
	default: // an answer without sender, such as the end of an editor
		var cmds []tea.Cmd
		for _, p := range slices.Clone(s.pages) {
			cmds = append(cmds, s.send(p, msg))
		}
		return s, tea.Batch(cmds...)
	}
	return s, nil
}

func (s *shell) resize() {
	g := ui.Layout(s.w, s.h)
	for _, p := range s.pages {
		p.scr.base().width, p.scr.base().height = g.W, g.H
	}
	s.over.width, s.over.height = g.W, g.H
}

// send gives a message to a page and closes the page if it is finished.
func (s *shell) send(p *running, msg tea.Msg) tea.Cmd {
	cmd := tagged(p.id, p.scr.update(msg))
	if e, ok := msg.(jobEndMsg); ok && p.scr.page().Busy == "" {
		if s.onEnd != nil {
			s.onEnd(e.err)
		}
		if m, ok := p.scr.model().(jobUIModel); ok {
			if m.took > notifyAfter {
				cmd = tea.Batch(cmd, notify(m.spec.title, map[bool]string{true: "finished after ", false: "did not work, after "}[e.err == nil]+clock(m.took), e.err != nil))
			}
		}
	}
	if b := p.scr.base(); b.backToMenu {
		b.backToMenu = false
		return tea.Batch(cmd, s.close(p))
	}
	return cmd
}

// notifyAfter: who waits only this long is still there.
const notifyAfter = 20 * time.Second

// notify shows a message of the desktop, if the terminal can do that and the
// user looks at something else.
func notify(title, text string, urgent bool) tea.Cmd {
	n := tea.Notification{Title: "proxkube: " + ui.T(title), Body: ui.T(text), OnlyWhenUnfocused: true}
	if urgent {
		n.Urgency = tea.UrgencyHigh
	}
	return tea.SendNotification(n)
}

// news tells about problems that were not there before.
func (s *shell) news(list []string) tea.Cmd {
	if len(list) == 0 {
		return nil
	}
	return notify(s.cfg.ClusterName, strings.Join(list, ", "), true)
}

// push opens a page on top of parent.
func (s *shell) push(name string, mk func(runtimeConfig, string) (screen, tea.Cmd), parent int) tea.Cmd {
	s.nextID++
	scr, cmd := mk(s.cfg, s.cfgPath)
	p := &running{id: s.nextID, name: name, scr: scr, parent: parent}
	scr.base().spinFrame = s.frame
	s.pages = append(s.pages, p)
	s.active = p.id
	s.resize()
	return tagged(p.id, cmd)
}

// drop forgets a page. Pages that stream something are told to stop.
func (s *shell) drop(p *running) {
	if c, ok := p.scr.model().(interface{ stop() }); ok {
		c.stop()
	}
	s.pages = slices.DeleteFunc(s.pages, func(q *running) bool { return q == p })
}

func (s *shell) close(p *running) tea.Cmd {
	s.drop(p)
	if s.active != p.id {
		return nil
	}
	s.active = 0
	if under := s.find1(p.parent); under != nil {
		s.active = under.id
		return s.send(under, resumedMsg{})
	}
	if s.section == 0 {
		return s.over.load()
	}
	return nil
}

// leavePages goes back to the section. What still works stays alive, with the
// pages under it.
func (s *shell) leavePages() {
	keep := map[int]bool{}
	for _, p := range s.pages {
		if p.scr.page().Busy != "" {
			for q := p; q != nil; q = s.find1(q.parent) {
				keep[q.id] = true
			}
		}
	}
	for _, p := range slices.Clone(s.pages) {
		if !keep[p.id] {
			s.drop(p)
		}
	}
	s.active = 0
}

func (s *shell) goSection(i int) tea.Cmd {
	s.leavePages()
	s.section = i
	if i == 0 {
		return s.over.load()
	}
	return nil
}

// run opens an entry of the catalog.
func (s *shell) run(e entry) tea.Cmd {
	for _, p := range s.pages { // it still works: show it again
		if p.name == e.action && p.scr.page().Busy != "" {
			s.section, s.active = e.section, p.id
			return nil
		}
	}
	if e.needsCfg && !s.cfgLoaded {
		return s.say("Create a configuration first: Settings → Configuration", true)
	}
	if p := s.busy(); p != nil && !e.looks {
		return s.say("Please wait, still running: "+p.scr.page().Busy, true)
	}
	s.leavePages()
	s.section = e.section
	return s.push(e.action, e.open, 0)
}

func (s *shell) say(text string, bad bool) tea.Cmd {
	return func() tea.Msg { return toastMsg{text: text, bad: bad} }
}

func (s *shell) reloadConfig(path string) {
	cfg, err := loadRuntimeConfig(path)
	if err != nil {
		return
	}
	s.cfg, s.cfgPath, s.cfgLoaded = cfg, path, true
	setValuesConfigPath(path)
	exportKubeconfig(cfg)
	s.over = newOverview(cfg, true)
	s.resize()
}

// ── keys and mouse ────────────────────────────────────────────────────────────

func (s *shell) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if s.leave {
		s.leave = false
		if k == "y" || k == "ctrl+c" {
			return s.end()
		}
		return nil
	}
	if s.help {
		s.help = false
		return nil
	}
	if s.find.open {
		return s.findKey(msg)
	}
	switch k {
	case "ctrl+c":
		return s.quit()
	case "ctrl+k", "ctrl+p":
		s.find = palette{open: true}
		return nil
	}
	p := s.find1(s.active)
	typing := p != nil && p.scr.page().Typing
	if !typing {
		if len(k) == 1 && k[0] >= '1' && int(k[0]-'1') < len(ui.Sections) {
			return s.goSection(int(k[0] - '1'))
		}
		if k == "?" {
			s.help = true
			return nil
		}
	}
	if p != nil {
		return s.send(p, msg)
	}
	return s.sectionKey(k)
}

// sectionKey is for the overview and the lists of the sections.
func (s *shell) sectionKey(k string) tea.Cmd {
	switch k {
	case "q":
		return s.quit()
	case "esc", "backspace":
		if s.section > 0 {
			return s.goSection(0)
		}
		return nil
	case "tab":
		return s.goSection((s.section + 1) % len(ui.Sections))
	case "shift+tab":
		return s.goSection((s.section + len(ui.Sections) - 1) % len(ui.Sections))
	}
	if s.section == 0 {
		cmd, action := s.over.key(k)
		if e, ok := entryFor(action); ok {
			return s.run(e)
		}
		return cmd
	}
	list := sectionEntries(s.section)
	at := s.hubAt[s.section]
	switch k {
	case "enter", "space":
		return s.run(list[at])
	default:
		s.hubAt[s.section] = hubMove(k, at, s.section, ui.Layout(s.w, s.h).W)
	}
	return nil
}

func (s *shell) quit() tea.Cmd {
	if s.busy() != nil {
		s.leave = true
		return nil
	}
	return s.end()
}

// end tells every page to stop what it has started.
func (s *shell) end() tea.Cmd {
	for _, p := range slices.Clone(s.pages) {
		s.drop(p)
	}
	return tea.Quit
}

// paste types pasted text into the page, line breaks end the input.
func (s *shell) paste(text string) tea.Cmd {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	var cmds []tea.Cmd
	for _, r := range line {
		if p := s.find1(s.active); s.find.open || p != nil && p.scr.page().Typing {
			cmds = append(cmds, s.key(tea.KeyPressMsg{Code: r, Text: string(r)}))
		}
	}
	return tea.Batch(cmds...)
}

func (s *shell) mouse(msg tea.MouseMsg) tea.Cmd {
	m := msg.Mouse()
	g := ui.Layout(s.w, s.h)
	switch msg.(type) {
	case tea.MouseWheelMsg:
		code := tea.KeyDown
		if m.Button == tea.MouseWheelUp {
			code = tea.KeyUp
		}
		return s.key(tea.KeyPressMsg{Code: code})
	case tea.MouseClickMsg:
		if m.Button != tea.MouseLeft || s.leave || s.help || s.find.open {
			return nil
		}
		if i := g.SectionAt(m.X, m.Y); i >= 0 {
			return s.goSection(i)
		}
		if s.active == 0 && s.section > 0 {
			if i := hubHit(s.section, m.X-g.X, m.Y-g.Y-g.TitleH+s.hubFrom[s.section], g.W); i >= 0 {
				s.hubAt[s.section] = i
				return s.run(sectionEntries(s.section)[i])
			}
		}
	}
	return nil
}

// ── view ──────────────────────────────────────────────────────────────────────

func (s *shell) View() tea.View {
	if s.w == 0 {
		return tea.NewView("")
	}
	f, page := s.render()
	v := tea.NewView(f)
	v.AltScreen = true
	v.ReportFocus = true // see notify
	v.BackgroundColor, v.ForegroundColor = ui.Back, ui.Text
	v.WindowTitle = "proxkube"
	if s.cfg.ClusterName != "" {
		v.WindowTitle += " · " + s.cfg.ClusterName
	}
	if !page.Plain {
		v.MouseMode = tea.MouseModeCellMotion
	}
	if p := s.busy(); p != nil {
		if pr := p.scr.page().Progress; pr > 0 {
			v.ProgressBar = tea.NewProgressBar(tea.ProgressBarDefault, int(pr*100))
		} else {
			v.ProgressBar = tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
		}
	}
	return v
}

func (s *shell) render() (string, ui.Page) {
	g := ui.Layout(s.w, s.h)
	var page ui.Page
	switch p := s.find1(s.active); {
	case p != nil:
		page = p.scr.page()
	case s.section == 0:
		page = s.over.page()
	default:
		page = s.hubPage(g)
	}
	w := min(64, s.w-4)
	switch {
	case s.leave:
		page.Dialog = ui.Danger(w, "Quit although something is running?", s.busyText()+"\n\nIt would be interrupted. You can also leave this page and go on working, it continues in the background.",
			ui.Key{Key: "y", Does: "quit anyway"}, ui.Key{Key: "any other key", Does: "stay"})
	case s.help:
		page.Dialog = ui.Dialog(w, "Keys", helpKeys, ui.Key{Key: "any key", Does: "close"})
	case s.find.open:
		page.Dialog = s.find.render(min(70, s.w-4), s.h)
	}
	f := ui.Frame{W: s.w, H: s.h, Section: s.section, Cluster: s.cfg.ClusterName, Page: page}
	f.State, f.Dot = s.state()
	if s.toast.text != "" && s.frame < s.toastEnd {
		f.Page.Keys = []ui.Key{{Key: map[bool]string{true: "▲", false: "✓"}[s.toast.bad], Does: s.toast.text}}
	}
	return f.Render(), page
}

func (s *shell) busyText() string {
	if p := s.busy(); p != nil {
		return p.scr.page().Busy
	}
	return ""
}

func (s *shell) state() (string, color.Color) {
	if b := s.busyText(); b != "" {
		return b, ui.Amber
	}
	if !s.cfgLoaded {
		return "No configuration", ui.Amber
	}
	return s.over.state()
}

const helpKeys = `1 … 7     go to a page
ctrl+k    find anything by its name
↑ ↓       select or scroll
⏎         open or confirm
esc       back
r         refresh
tab       next page
ctrl+c    quit

You can also click. To select text with the mouse, hold Shift (Option on a Mac).`

// runMainMenu shows the interactive interface until the user quits.
func runMainMenu(cfg runtimeConfig, cfgPath string, cfgLoaded bool) error {
	ui.SetLanguage(chosenLanguage())
	_, err := tea.NewProgram(newShell(cfg, cfgPath, cfgLoaded)).Run()
	return err
}

// runPage opens one page at once. An error of a command that was run there is
// the error of the program, so that scripts notice it.
func runPage(cfg runtimeConfig, cfgPath string, section int, name string, mk openFunc) error {
	ui.SetLanguage(chosenLanguage())
	s := newShell(cfg, cfgPath, true)
	s.section = section
	s.first = func() tea.Cmd { return s.push(name, mk, 0) }
	var failed error
	s.onEnd = func(err error) { failed = err }
	if _, err := tea.NewProgram(s).Run(); err != nil {
		return err
	}
	return failed
}
