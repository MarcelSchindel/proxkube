package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/addon/values"
	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_gitvalues.go – changes the values of an add-on in Git with the editor
// of the user.

type gitValuesUIModel struct {
	screenBase
	cfg      runtimeConfig
	addon    string
	old, sha string
	name     string // the file in Git
	file     string // the copy that is being edited
	what     string
	done     string
	err      error
}

type gitValuesMsg struct {
	text, sha, name string
	err             error
}

type gitEditedMsg struct{ err error }

type gitSavedMsg struct{ err error }

func editGitValues(name string) openFunc {
	return func(cfg runtimeConfig, _ string) (screen, tea.Cmd) {
		m := gitValuesUIModel{cfg: cfg, addon: name, what: "Fetching the values from Git …"}
		return newScreen(m), func() tea.Msg {
			ctx, cancel := gitopsContext()
			defer cancel()
			text, sha, files, err := gitopspkg.File(ctx, cfg, buildGitopsDeps(), name, "")
			msg := gitValuesMsg{text: text, sha: sha, err: err}
			if len(files) > 0 {
				msg.name = files[0]
			}
			return msg
		}
	}
}

// stop removes the copy, it can contain passwords.
func (m gitValuesUIModel) stop() {
	if m.file != "" {
		_ = os.RemoveAll(filepath.Dir(m.file))
	}
}

func (m gitValuesUIModel) fail(err error) (gitValuesUIModel, tea.Cmd) {
	m.err, m.what = err, ""
	return m, nil
}

func (m gitValuesUIModel) update(msg tea.Msg) (gitValuesUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case gitValuesMsg:
		if msg.err != nil {
			return m.fail(msg.err)
		}
		m.old, m.sha, m.name = msg.text, msg.sha, msg.name
		dir, err := os.MkdirTemp("", "proxkube-values-") // only for this user
		if err != nil {
			return m.fail(err)
		}
		m.file = filepath.Join(dir, m.addon+".yaml")
		if err := os.WriteFile(m.file, []byte(m.old), 0o600); err != nil {
			return m.fail(err)
		}
		m.what = "Save and close the editor to go on …"
		return m, tea.ExecProcess(editorCommand(m.file), func(err error) tea.Msg { return gitEditedMsg{err} })
	case gitEditedMsg:
		return m.edited(msg.err)
	case gitSavedMsg:
		if msg.err != nil {
			return m.fail(msg.err)
		}
		m.what, m.done = "", "Saved in Git. Argo CD applies it within some minutes."
	case tea.KeyPressMsg:
		if isBack(msg.String()) || msg.String() == "enter" && m.what == "" {
			m.backToMenu = true
		}
	}
	return m, nil
}

func (m gitValuesUIModel) edited(err error) (gitValuesUIModel, tea.Cmd) {
	if err != nil {
		return m.fail(fmt.Errorf("editor: %w", err))
	}
	b, err := os.ReadFile(m.file)
	if err != nil {
		return m.fail(err)
	}
	text := string(b)
	switch {
	case text == m.old:
		m.what, m.done = "", "Nothing was changed."
		return m, nil
	case strings.TrimSpace(text) == "":
		return m.fail(errors.New("the file is empty, nothing was saved"))
	}
	if err := values.Validate(text); err != nil {
		return m.fail(fmt.Errorf("nothing was saved, the file is not valid: %w", err))
	}
	m.what = "Saving in Git …"
	cfg, name, file, sha := m.cfg, m.addon, m.name, m.sha
	return m, func() tea.Msg {
		ctx, cancel := gitopsContext()
		defer cancel()
		return gitSavedMsg{gitopspkg.Save(ctx, cfg, buildGitopsDeps(), name, file, text, sha)}
	}
}

func (m gitValuesUIModel) page() ui.Page {
	p := ui.Page{Title: "Values of " + m.addon, Sub: "in Git", Keys: []ui.Key{keyBack}}
	switch {
	case m.err != nil:
		p.Body = ui.Result(false, "That did not work", m.err.Error(), m.width)
	case m.done != "":
		p.Body = ui.Result(true, m.done, "", m.width)
	default:
		p.Body = ui.Loading(m.spinFrame, m.what)
	}
	return p
}
