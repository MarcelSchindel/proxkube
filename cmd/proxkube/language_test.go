package main

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// words that only an English sentence has
var english = regexp.MustCompile(`(?i)\b(the|is|are|and|of|your|with|this|from|not|all|for|has|have|when|what|which|every|nothing|looking|will|can|they|it)\b`)

// not ours, or the same in both languages
var notOurs = regexp.MustCompile(`^(\[|https?:|claude mcp|20:1|".*"|Name: |Container |Successfully |Back-off |Replica on|Node homelab|CVE|Out of bounds|3\.0\.2  Out|kubectl|Deutsch · English)`)

func TestEveryPageInGerman(t *testing.T) {
	cfg, path := demoCluster(t)
	missing := map[string]bool{}
	ui.Untranslated(func(s string) { missing[s] = true })
	ui.SetLanguage("de")
	t.Cleanup(func() { ui.SetLanguage("en"); ui.Untranslated(nil) })
	r := newTUI(t, cfg, path, true, 112, 31)
	r.settle()
	r.want("Übersicht", "Einstellungen", "Braucht Aufmerksamkeit")
	r.save("de-overview")
	check := func(name string) {
		for _, s := range [][2]int{{80, 24}, {46, 34}, {40, 12}} { // the longer words need room, the English test has all sizes
			r.size(s[0], s[1])
			r.fits("German " + name)
		}
		r.size(112, 31)
		r.save("de-" + name)
	}
	for i := 1; i < 7; i++ {
		r.press(string(rune('1' + i)))
		check("section-" + string(rune('1'+i)))
	}
	for _, e := range catalog() {
		for _, s := range []string{e.title, e.desc, e.group} {
			if ui.T(s) == s && !slices.Contains([]string{"Claude", "Nautik", "Logs", "Volumes", "Apps", "Add-ons", "Nodes", "Cluster", "Updates", "Vault", "proxkube"}, s) {
				t.Errorf("no German text for %q", s)
			}
		}
		r.do(r.s.run(e))
		r.settle()
		check(e.action)
		for range 6 {
			r.press("esc")
			r.settle()
		}
	}
	for s := range missing {
		if strings.Contains(s, "id_rsa.pub") || strings.HasPrefix(s, "— ") { // a part of a longer line
			continue
		}
		if len(s) > 3 && english.MatchString(s) && !notOurs.MatchString(s) {
			t.Errorf("no German text for %q", s)
		}
	}
}

func TestTranslation(t *testing.T) {
	ui.SetLanguage("de")
	t.Cleanup(func() { ui.SetLanguage("en") })
	for en, de := range map[string]string{
		"Backups":                           "Sicherung",
		"  Backups  ":                       "  Sicherung  ",
		"3 problems":                        "3 Probleme",
		"1 address":                         "1 Adresse",
		"Sundays at 03:00":                  "Sonntags um 03:00",
		"Type delete to confirm":            "delete eintippen, um zu bestätigen", // the word must stay
		"✓ all 31 checks are fine":          "✓ alle 31 Prüfungen in Ordnung",
		"homelab-worker-1 is switched off":  "homelab-worker-1 ist ausgeschaltet",
		"something nobody has translated":   "something nobody has translated",
		"The data of the apps is backed up": "Die Daten der Apps sind gesichert", // from the Windows app
	} {
		if got := ui.T(en); got != de {
			t.Errorf("%q: %q, want %q", en, got, de)
		}
	}
	if l := ui.LogLine("Nothing found."); !strings.Contains(l, "Nothing found.") {
		t.Error("a log was translated:", l)
	}
}

func TestChosenLanguage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, k := range []string{"PROXKUBE_LANG", "LC_ALL", "LC_MESSAGES"} {
		t.Setenv(k, "")
	}
	for env, want := range map[string]string{"de_DE.UTF-8": "de", "en_US.UTF-8": "en", "C": "en", "": "en"} {
		t.Setenv("LANG", env)
		if got := chosenLanguage(); got != want {
			t.Errorf("%q: %s", env, got)
		}
	}
	t.Setenv("LANG", "de_DE.UTF-8")
	if err := os.MkdirAll(proxkubeDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(languageFile(), []byte("en\n"), 0o600); err != nil || chosenLanguage() != "en" {
		t.Error("the choice does not win:", err)
	}
}
