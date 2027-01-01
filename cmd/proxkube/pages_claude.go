package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/mcpserver"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_claude.go – what Claude may do. Claude starts "proxkube mcp", which only
// reads. What changes something is done here, while this interface is open.

var claudeLevels = []string{"nothing", "look only", "also install and back up", "also dangerous things, you confirm each"}

func claudeDesk() mcpserver.Desk {
	return mcpserver.Desk{Dir: filepath.Join(proxkubeDir(), "claude")}
}

func allowClaude(level mcpserver.Level, path string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if path, err = filepath.Abs(path); err != nil {
		return err
	}
	return claudeDesk().Allow(mcpserver.State{Level: level, Engine: exe, Config: path})
}

var openClaude = report("Claude looks after the cluster", "", func(_ runtimeConfig, path string) (reportData, error) {
	desk := claudeDesk()
	st, err1 := desk.State()
	exe, err2 := os.Executable()
	if err := errors.Join(err1, err2); err != nil {
		return reportData{}, err
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	cmd := "claude mcp add --scope user proxkube -- " + quote(exe) + " mcp --control " + quote(desk.Dir)
	conf, err := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"proxkube": map[string]any{"command": exe, "args": []string{"mcp", "--control", desk.Dir}}}}, "", "  ")
	if err != nil {
		return reportData{}, err
	}
	level := min(max(int(st.Level), 0), len(claudeLevels)-1)
	d := reportData{sub: "Ask it how the cluster is doing", plain: true, right: ui.C(ui.Dim, "Claude may: ") + ui.B(ui.White, claudeLevels[level]),
		keys: []rowAction{{key: "w", label: "what it may do", do: func() tea.Cmd { return open("claude-level", claudeForm(claudeLevels[level])) }}}}
	if level > 0 {
		d.keys = append(d.keys, rowAction{key: "c", label: "copy for Claude Code", do: func() tea.Cmd { return copyText("Command", cmd) }}, rowAction{key: "d", label: "copy for Claude Desktop", do: func() tea.Cmd { return copyText("Settings", string(conf)) }})
	}
	d.draw = func(w int) []string {
		out := ui.Wrap("Claude can look at nodes, apps, logs and checks, and explain what is wrong. If you allow it, it also installs and backs up. What it reads goes to Anthropic. proxkube removes passwords before that, as far as it recognises them.", w)
		out = append(out, "")
		out = append(out, ui.Wrap("It acts only while this interface is open, and you see everything here. It can never order or cancel servers, or delete the cluster.", w)...)
		if level == 0 {
			return append(out, "", ui.B(ui.Soft, "w")+"  "+ui.C(ui.Text, "Choose first what it may do."))
		}
		out = append(out, "", ui.B(ui.White, "Claude Code"), ui.C(ui.Dim, "Run this once in a terminal:"))
		for _, l := range ui.Wrap(cmd, w) {
			out = append(out, ui.C(ui.Soft, l))
		}
		out = append(out, "", ui.B(ui.White, "Claude Desktop"), ui.C(ui.Dim, "Put this into claude_desktop_config.json:"))
		for _, l := range strings.Split(string(conf), "\n") {
			out = append(out, ui.C(ui.Soft, ui.Cut(l, w)))
		}
		return out
	}
	return d, nil
})

func claudeForm(now string) openFunc {
	return form("What may Claude do?", "", "Dangerous things, such as removing an app or going back to a backup, wait for you: you type a word to allow them.", "Save",
		[]field{{label: "Claude may", value: now, options: claudeLevels}}, func(v []string) tea.Cmd {
			return func() tea.Msg { return claudeMsg{mcpserver.Level(slices.Index(claudeLevels, v[0]))} }
		})
}

// claudeMsg sets what Claude may do.
type claudeMsg struct{ level mcpserver.Level }

// setClaude is called after the form and when another cluster is opened.
func (s *shell) setClaude(level mcpserver.Level) tea.Cmd {
	if err := allowClaude(level, s.cfgPath); err != nil {
		return s.say(err.Error(), true)
	}
	s.claude = level
	return toast("Claude may now: " + claudeLevels[level])
}

// initClaude takes over what was allowed before.
func (s *shell) initClaude() {
	st, err := claudeDesk().State()
	if err != nil || st.Level <= mcpserver.Off || st.Level > mcpserver.Confirm || !s.cfgLoaded {
		return
	}
	if allowClaude(st.Level, s.cfgPath) == nil {
		s.claude = st.Level
		claudeDesk().Clean(time.Now())
	}
}

// lookForClaude starts what Claude asks for. One thing at a time.
func (s *shell) lookForClaude() tea.Cmd {
	if s.claude < mcpserver.Change || s.frame%10 != 0 {
		return nil
	}
	desk := claudeDesk()
	st, err := desk.State() // another window may have changed it
	abs, _ := filepath.Abs(s.cfgPath)
	if err != nil || st.Config != abs {
		return nil
	}
	s.claude = st.Level
	var cmds []tea.Cmd
	for _, r := range desk.Take(st.Level, time.Now()) {
		if s.busy() != nil || s.claudeAsks() {
			desk.Answer(r.ID, "failed", "Another action is running in proxkube.")
			continue
		}
		cmds = append(cmds, s.runForClaude(desk, r))
	}
	return tea.Batch(cmds...)
}

const claudePage = "claude-job"

func (s *shell) claudeAsks() bool {
	return slices.ContainsFunc(s.pages, func(p *running) bool { return p.name == claudePage && p.scr.page().Typing })
}

func (s *shell) runForClaude(desk mcpserver.Desk, r mcpserver.Request) tea.Cmd {
	what := "proxkube " + strings.Join(r.Args, " ")
	spec := jobSpec{title: "Claude: " + strings.Join(r.Args, " "), args: r.Args, watch: func(state, line string) {
		if state == "" {
			desk.Log(r.ID, line)
			return
		}
		desk.Answer(r.ID, state, "")
	}}
	if r.Need < mcpserver.Confirm {
		was := s.active
		cmd := s.push(claudePage, job(spec), 0)
		s.active = was // it works in the background, nobody is interrupted
		return tea.Batch(cmd, toast(spec.title))
	}
	desk.Answer(r.ID, "waiting", "")
	spec.danger, spec.word = true, "allow" // not just ⏎: the question may come while you type
	spec.ask = "Claude wants to run this:\n\n" + what + "\n\nAllow it only if you want this right now."
	return tea.Batch(s.push(claudePage, job(spec), s.active), notify("Claude needs your answer", what, true))
}
