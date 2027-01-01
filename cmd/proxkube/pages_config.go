package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_config.go – the configuration of the cluster: groups at the left, the
// fields of one group at the right. Every change is saved at once.

type configUIModel struct {
	screenBase
	path    string
	env     map[string]string
	groups  []cfgGroup
	group   int
	field   int
	inGroup bool // the cursor is in the fields
	editing bool
	show    bool // passwords in plain text
	input   string
	cursor  int
	option  int
	search  string
	asking  bool
	err     error
}

func openConfig(cfg runtimeConfig, path string) (screen, tea.Cmd) {
	if path == "" {
		path = core.DefaultConfigPath()
	}
	m := configUIModel{path: path}
	m.env, m.err = core.ParseEnvFile(path)
	if errors.Is(m.err, os.ErrNotExist) {
		return openSetup(cfg, path)
	}
	m.filter()
	return newScreen(m), nil
}

// filter lists the groups, with what is in the file but not known at the end.
func (m *configUIModel) filter() {
	all := slices.Clone(configGroups)
	known := knownKeys()
	var other cfgGroup
	for _, k := range slices.Sorted(mapKeys(m.env)) {
		if !known[k] {
			typ := cfgString
			if isSecretKey(k) {
				typ = cfgPassword
			}
			other.Fields = append(other.Fields, cfgFieldDef{Key: k, Type: typ, Label: k})
		}
	}
	if other.Title = "OTHER"; len(other.Fields) > 0 {
		all = append(all, other)
	}
	m.groups = all
	if q := strings.ToLower(m.search); q != "" {
		m.groups = nil
		for _, g := range all {
			hit := cfgGroup{Title: g.Title}
			for _, f := range g.Fields {
				if strings.Contains(strings.ToLower(g.Title+" "+f.Label+" "+f.Key+" "+f.Desc), q) {
					hit.Fields = append(hit.Fields, f)
				}
			}
			if len(hit.Fields) > 0 {
				m.groups = append(m.groups, hit)
			}
		}
	}
	m.group = min(m.group, max(len(m.groups)-1, 0))
	m.field = 0
}

func (m configUIModel) current() (cfgFieldDef, bool) {
	if m.group >= len(m.groups) || m.field >= len(m.groups[m.group].Fields) {
		return cfgFieldDef{}, false
	}
	return m.groups[m.group].Fields[m.field], true
}

func (m configUIModel) update(msg tea.Msg) (configUIModel, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch {
	case m.editing:
		return m.edit(k)
	case m.asking:
		return m.searchKey(k), nil
	}
	return m.move(k.String())
}

func (m configUIModel) searchKey(k tea.KeyPressMsg) configUIModel {
	switch k.String() {
	case "enter", "down":
		m.asking, m.inGroup = false, true
	case "esc":
		m.asking, m.search = false, ""
		m.filter()
	default:
		m.search, _ = editText(m.search, len([]rune(m.search)), k)
		m.group = 0
		m.filter()
	}
	return m
}

func (m configUIModel) move(k string) (configUIModel, tea.Cmd) {
	switch k {
	case "/", "f":
		m.asking = true
	case "p":
		m.show = !m.show
	case "e":
		return m, editConfigFile(m.path)
	case "right", "l", "tab":
		m.inGroup = true
	case "left", "h", "shift+tab":
		m.inGroup = false
	case "enter", "space":
		if !m.inGroup {
			m.inGroup = true
			return m, nil
		}
		return m.activate()
	case "esc", "q", "backspace":
		switch {
		case m.inGroup:
			m.inGroup = false
		case m.search != "":
			m.search = ""
			m.filter()
		default:
			m.backToMenu = true
		}
	default:
		if m.inGroup && m.group < len(m.groups) {
			m.field = moveCursor(k, m.field, len(m.groups[m.group].Fields), max(m.height-8, 1))
		} else if g := moveCursor(k, m.group, len(m.groups), max(m.height-4, 1)); g != m.group {
			m.group, m.field = g, 0
		}
	}
	return m, nil
}

func (m configUIModel) activate() (configUIModel, tea.Cmd) {
	f, ok := m.current()
	if !ok {
		return m, nil
	}
	v := m.env[f.Key]
	switch f.Type {
	case cfgBool:
		return m.save(f.Key, fmt.Sprint(!strings.EqualFold(v, "true")))
	case cfgSelect:
		m.option = max(slices.Index(f.Options, v), 0)
	}
	m.editing, m.input, m.cursor = true, v, len([]rune(v))
	return m, nil
}

func (m configUIModel) edit(k tea.KeyPressMsg) (configUIModel, tea.Cmd) {
	f, _ := m.current()
	switch k.String() {
	case "esc":
		m.editing = false
		return m, nil
	case "enter":
		m.editing = false
		if f.Type == cfgSelect {
			return m.save(f.Key, f.Options[m.option])
		}
		return m.save(f.Key, strings.TrimSpace(m.input))
	}
	if f.Type == cfgSelect {
		switch k.String() {
		case "left", "up", "h", "k":
			m.option = (m.option + len(f.Options) - 1) % len(f.Options)
		case "right", "down", "l", "j", "tab", "space":
			m.option = (m.option + 1) % len(f.Options)
		}
		return m, nil
	}
	m.input, m.cursor = editText(m.input, m.cursor, k)
	return m, nil
}

func (m configUIModel) save(key, value string) (configUIModel, tea.Cmd) {
	if m.env[key] == value {
		return m, nil
	}
	if err := core.SetConfigValues(m.path, map[string]string{key: value}); err != nil {
		return m, func() tea.Msg { return toastMsg{text: err.Error(), bad: true} }
	}
	m.env[key] = value
	path := m.path
	return m, tea.Batch(func() tea.Msg { return configMsg{path: path} }, toast(key+" saved"))
}

func editConfigFile(path string) tea.Cmd {
	return tea.Sequence(editFile(path, "Configuration read again", ""), func() tea.Msg { return configMsg{path: path} })
}

func (m configUIModel) value(f cfgFieldDef, w int) string {
	v := m.env[f.Key]
	switch {
	case f.Type == cfgBool && strings.EqualFold(v, "true"):
		return ui.C(ui.Green, "● on")
	case f.Type == cfgBool:
		return ui.C(ui.Dim, "○ off")
	case v == "":
		return ui.C(ui.Dim, "–")
	case f.Type == cfgPassword && !m.show:
		return ui.C(ui.Dim, "••••••••")
	}
	return ui.C(ui.Soft, ui.Cut(v, w))
}

// groupNames are the ones that are not just a capital letter and the rest.
var groupNames = map[string]string{"PROXMOX API TOKEN": "Proxmox API token", "VM TEMPLATE": "VM template", "HAPROXY LOAD BALANCER": "Load balancer", "CERT-MANAGER": "cert-manager", "EXTERNAL-DNS": "ExternalDNS",
	"METALLB": "MetalLB", "ARGOCD": "Argo CD", "WOODPECKER CI": "Woodpecker CI", "FLUX CD": "Flux CD", "GITOPS": "GitOps", "PROXKUBE MOBILE": "iPhone app", "UPTIME KUMA": "Uptime Kuma"}

func groupTitle(s string) string {
	s, _, _ = strings.Cut(s, " (")
	if n := groupNames[s]; n != "" {
		return n
	}
	return s[:1] + strings.ToLower(s[1:])
}

func (m configUIModel) page() ui.Page {
	p := ui.Page{Title: "Configuration", Sub: m.path, Typing: m.editing || m.asking,
		Keys: []ui.Key{keySelect, {Key: "⏎", Does: "change"}, {Key: "/", Does: "search"}, {Key: "p", Does: "show passwords"}, {Key: "e", Does: "open in the editor"}, keyBack}}
	if m.err != nil {
		p.Body = ui.Result(false, "The configuration cannot be read", m.err.Error(), m.width)
		return p
	}
	if m.editing {
		p.Keys = []ui.Key{{Key: "⏎", Does: "save"}, {Key: "esc", Does: "cancel"}}
		if f, _ := m.current(); f.Type == cfgSelect {
			p.Keys = append([]ui.Key{{Key: "←→", Does: "choose"}}, p.Keys...)
		}
	}
	h, top := m.height, ""
	if m.asking || m.search != "" {
		top = ui.C(ui.Dim, "Search  ") + ui.Raw(ui.White, m.search)
		if m.asking {
			top = ui.C(ui.Dim, "Search  ") + ui.Input(m.search, len([]rune(m.search)), 32)
		}
		top += "\n\n"
		h -= 2
	}
	if len(m.groups) == 0 {
		p.Body = top + ui.C(ui.Dim, "Nothing found.")
		return p
	}
	if m.width < 64 { // one after the other
		if m.inGroup {
			p.Body = top + m.fieldList(m.width, h)
		} else {
			p.Body = top + m.groupList(m.width, h)
		}
		return p
	}
	gw := 26
	if m.width < 76 {
		gw = 20
	}
	p.Body = top + ui.Beside(1, m.groupList(gw, h), m.fieldList(m.width-gw-1, h))
	return p
}

func (m configUIModel) groupList(w, h int) string {
	vis := max(h-2, 1)
	from := ui.Keep(m.group, 0, vis, len(m.groups))
	var lines []string
	for i := from; i < min(len(m.groups), from+vis); i++ {
		t := ui.Pad(groupTitle(m.groups[i].Title), w-6)
		if i == m.group {
			c := ui.Chip(ui.White, ui.Select, t)
			if m.inGroup {
				c = " " + ui.B(ui.White, t)
			}
			lines = append(lines, c)
			continue
		}
		lines = append(lines, " "+ui.C(ui.Dim, t))
	}
	for len(lines) < vis {
		lines = append(lines, "")
	}
	return ui.Card(w, "", strings.Join(lines, "\n"))
}

func (m configUIModel) fieldList(w, h int) string {
	g := m.groups[m.group]
	in := w - 4
	f, _ := m.current()
	desc := ui.Wrap(f.Desc, in)
	if len(desc) > 3 {
		desc = desc[:3]
	}
	for len(desc) < 3 {
		desc = append(desc, "")
	}
	vis := max(h-2-len(desc)-2, 1)
	from := ui.Keep(m.field, 0, vis, len(g.Fields))
	lw := min(max(in*2/5, 16), 34)
	var lines []string
	for i := from; i < min(len(g.Fields), from+vis); i++ {
		x := g.Fields[i]
		label := ui.Pad(x.Label, lw-2)
		if i == m.field && m.inGroup {
			lines = append(lines, ui.Chip(ui.White, ui.Select, label)+"  "+m.control(x, in-lw-2))
			continue
		}
		lines = append(lines, " "+ui.C(ui.Text, label)+"   "+m.value(x, in-lw-2))
	}
	for len(lines) < vis {
		lines = append(lines, "")
	}
	lines = append(lines, ui.Rule(in), ui.C(ui.Dim, f.Key))
	for _, d := range desc {
		lines = append(lines, ui.C(ui.Text, d))
	}
	return ui.Card(w, groupTitle(g.Title), strings.Join(lines[:min(len(lines), h-2)], "\n"))
}

func (m configUIModel) control(f cfgFieldDef, w int) string {
	if !m.editing {
		return m.value(f, w)
	}
	if f.Type == cfgSelect {
		return ui.B(ui.Soft, "‹") + " " + ui.B(ui.White, f.Options[m.option]) + " " + ui.B(ui.Soft, "›")
	}
	text := m.input
	if f.Type == cfgPassword && !m.show {
		text = strings.Repeat("•", len([]rune(text)))
	}
	return ui.Input(text, m.cursor, w)
}
