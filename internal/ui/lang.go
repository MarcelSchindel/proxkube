package ui

import (
	_ "embed" // de.json
	"encoding/json"
	"image/color"
	"regexp"
	"slices"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	assets "github.com/MarcelSchindel/proxkube/desktop/ProxkubeDesktop/Assets"
)

// lang.go – German. The texts are English in the code and are translated when
// they are drawn, like in the Windows app (Core/Lang.cs, the other way round).
// What the user types, logs and the output of commands are never translated.

//go:embed de.json
var german []byte

type pattern struct {
	re   *regexp.Regexp
	head string // literal text at the start, to rule most of them out quickly
	to   string
	// loose: so little text of its own that it only counts for short values
	loose bool
}

type language struct {
	exact    map[string]string
	patterns []pattern
	mu       sync.Mutex
	memo     map[string]string
	missing  func(string) // tests
}

var current *language // nil: English

// SetLanguage chooses "de" or "en".
func SetLanguage(l string) {
	current = nil
	if l == "de" {
		current = loadGerman()
	}
}

// Language is "de" or "en".
func Language() string {
	if current != nil {
		return "de"
	}
	return "en"
}

var hole = regexp.MustCompile(`\{(\d+)\}`)

var loadGerman = sync.OnceValue(func() *language {
	l := &language{exact: map[string]string{}, memo: map[string]string{}}
	var own, app map[string]string
	if err := json.Unmarshal(german, &own); err != nil {
		panic(err) // the tests load it
	}
	if err := json.Unmarshal(assets.English, &app); err != nil {
		panic(err)
	}
	for en, de := range own {
		l.add(en, de)
	}
	for de, en := range app {
		if fixed := strings.TrimSpace(hole.ReplaceAllString(en, "")); len(fixed) < 4 || fixed != en && len(fixed) < 8 {
			continue // "{0} ({1})" would match anything
		}
		if _, ok := own[en]; !ok {
			l.add(en, de)
		}
	}
	// the most exact one first
	slices.SortStableFunc(l.patterns, func(a, b pattern) int {
		if n := len(b.re.String()) - len(a.re.String()); n != 0 {
			return n
		}
		return strings.Compare(a.re.String(), b.re.String())
	})
	return l
})

func (l *language) add(en, de string) {
	at := hole.FindAllStringIndex(en, -1)
	if at == nil {
		if old, ok := l.exact[en]; !ok || de < old { // several German texts can mean the same
			l.exact[en] = de
		}
		return
	}
	var re strings.Builder
	re.WriteString("(?s)^")
	last := 0
	for _, m := range at {
		re.WriteString(regexp.QuoteMeta(en[last:m[0]]) + "(.+?)")
		last = m[1]
	}
	re.WriteString(regexp.QuoteMeta(en[last:]) + "$")
	l.patterns = append(l.patterns, pattern{regexp.MustCompile(re.String()), en[:at[0][0]], renumber(en, de), at[0][0] == 0 && len(strings.TrimSpace(hole.ReplaceAllString(en, ""))) < 12})
}

// renumber turns {3} into the place of the group that catches it.
func renumber(en, de string) string {
	group := map[string]string{}
	for i, m := range hole.FindAllStringSubmatch(en, -1) {
		group[m[1]] = string(rune('1' + i))
	}
	return hole.ReplaceAllStringFunc(de, func(s string) string { return "\x00" + group[s[1:len(s)-1]] })
}

// counted are the words that follow a number.
var counted = map[string][2]string{
	"add-on": {"Add-on", "Add-ons"}, "address": {"Adresse", "Adressen"}, "app": {"App", "Apps"}, "check": {"Prüfung", "Prüfungen"}, "cluster": {"Cluster", "Cluster"}, "control plane": {"Control-Plane", "Control-Planes"},
	"image": {"Image", "Images"}, "node": {"Node", "Nodes"}, "offer": {"Angebot", "Angebote"}, "order": {"Bestellung", "Bestellungen"}, "pod": {"Pod", "Pods"}, "problem": {"Problem", "Probleme"}, "program": {"Programm", "Programme"}, "Proxmox server": {"Proxmox-Server", "Proxmox-Server"},
	"server": {"Server", "Server"}, "setting": {"Einstellung", "Einstellungen"}, "update": {"Update", "Updates"}, "VM": {"VM", "VMs"}, "volume": {"Volume", "Volumes"}, "warning": {"Warnung", "Warnungen"}, "day": {"Tag", "Tage"}, "second": {"Sekunde", "Sekunden"},
}

// short is one word, or a number with up to three words after it.
var short = regexp.MustCompile(`^(\S+|[\d.,]+( \S+){1,3})$`)

var number = regexp.MustCompile(`^(\d+) (.+)$`)

// T translates a text. Spaces around it and a sign in front stay.
func T(s string) string {
	l := current
	if l == nil || s == "" || strings.Contains(s, "\x1b") {
		return s
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.translate(s, 0)
}

func (l *language) translate(s string, depth int) string {
	if r, ok := l.memo[s]; ok {
		return r
	}
	core := strings.TrimSpace(s)
	r, ok := l.lookup(core, depth)
	if !ok {
		r, ok = l.inParts(core, depth)
	}
	if !ok {
		if l.missing != nil && depth == 0 {
			l.missing(core)
		}
		r = s
	} else {
		at := strings.Index(s, core)
		r = s[:at] + r + s[at+len(core):]
	}
	if len(l.memo) > 20000 {
		clear(l.memo)
	}
	l.memo[s] = r
	return r
}

// signs stand in front of a text and mean the same in every language.
const signs = "✓✗▲→●○·"

// inParts translates what is made of several texts.
func (l *language) inParts(s string, depth int) (string, bool) {
	for _, sep := range []string{"\n", " · "} {
		if strings.Contains(s, sep) {
			parts := strings.Split(s, sep)
			for i := range parts {
				parts[i] = l.translate(parts[i], depth)
			}
			return strings.Join(parts, sep), true
		}
	}
	sign, rest, _ := strings.Cut(s, " ")
	if rest = strings.TrimSpace(rest); rest == "" || !strings.Contains(signs, sign) {
		return s, false
	}
	r, ok := l.lookup(rest, depth)
	return s[:len(s)-len(rest)] + r, ok
}

func (l *language) lookup(s string, depth int) (string, bool) {
	if s == "" {
		return s, true
	}
	if de, ok := l.exact[s]; ok {
		return de, true
	}
	if de, ok := count(s); ok {
		return de, true
	}
	if depth > 3 {
		return s, false
	}
	for _, p := range l.patterns {
		if !strings.HasPrefix(s, p.head) {
			continue
		}
		m := p.re.FindStringSubmatch(s)
		if m == nil || p.loose && slices.ContainsFunc(m[1:], func(v string) bool { return !short.MatchString(v) }) {
			continue
		}
		out := p.to
		for i, v := range m[1:] {
			if !strings.HasPrefix(p.head, "Type ") { // a word to type stays as it is
				v = l.translate(v, depth+1)
			}
			out = strings.ReplaceAll(out, "\x00"+string(rune('1'+i)), v)
		}
		return out, true
	}
	return s, false
}

// count translates "3 problems".
func count(s string) (string, bool) {
	m := number.FindStringSubmatch(s)
	if m == nil {
		return s, false
	}
	if w, ok := counted[m[2]]; ok && m[1] == "1" {
		return m[1] + " " + w[0], true
	}
	w, ok := counted[strings.TrimSuffix(m[2], "s")]
	return m[1] + " " + w[1], ok
}

// Raw colours text that is not ours: logs, names, what a command printed.
func Raw(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }

// Untranslated calls f with every text that has no German one, for tests.
func Untranslated(f func(string)) {
	l := loadGerman()
	l.mu.Lock()
	defer l.mu.Unlock()
	clear(l.memo)
	l.missing = f
}
