package main

import (
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_language.go – German or English. Only the interface is translated, what
// commands print stays English, so that scripts can rely on it.

func languageFile() string { return filepath.Join(proxkubeDir(), "language") }

// chosenLanguage is what the user has chosen, or the one of the computer.
func chosenLanguage() string {
	if b, err := os.ReadFile(languageFile()); err == nil {
		return strings.TrimSpace(string(b))
	}
	for _, k := range []string{"PROXKUBE_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			if strings.HasPrefix(strings.ToLower(v), "de") {
				return "de"
			}
			return "en"
		}
	}
	return "en"
}

var openLanguage = browse("Language", "", func(runtimeConfig, string) (browserData, error) {
	d := browserData{sub: "Deutsch · English", columns: []ui.Column{{Title: "Language"}}}
	for _, l := range [][2]string{{"de", "Deutsch"}, {"en", "English"}} {
		name := ui.Raw(ui.White, l[1])
		if ui.Language() == l[0] {
			name = ui.Raw(ui.Green, "● ") + name
		}
		d.rows = append(d.rows, browserRow{cells: []string{name}, actions: []rowAction{{label: "choose", do: func() tea.Cmd {
			return func() tea.Msg {
				if err := os.MkdirAll(proxkubeDir(), 0o700); err != nil {
					return toastMsg{text: err.Error(), bad: true}
				}
				if err := os.WriteFile(languageFile(), []byte(l[0]+"\n"), 0o600); err != nil {
					return toastMsg{text: err.Error(), bad: true}
				}
				return languageMsg{l[0]}
			}
		}}}})
	}
	return d, nil
})

type languageMsg struct{ to string }
