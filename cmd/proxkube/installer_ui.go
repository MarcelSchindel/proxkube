package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	rw "github.com/mattn/go-runewidth"
)

var installLogFile = filepath.Join(os.TempDir(), "proxkube-install.log")

// ── colour palette ────────────────────────────────────────────────────────────

var (
	clrBorder  = tui.ColorAccentBold // violet
	clrTitle   = tui.ColorAccent     // light violet
	clrAccent  = tui.ColorAccentDim  // indigo
	clrBlue    = tui.ColorInfo
	clrGreen   = tui.ColorSuccess
	clrAmber   = tui.ColorWarn
	clrRed     = tui.ColorDanger
	clrGray    = tui.ColorTextMuted
	clrDim     = tui.ColorTextDimmest
	clrWhite   = lipgloss.Color("#F3F4F6")
	clrMuted   = tui.ColorTextDimmer
	clrEvGreen = lipgloss.Color("#10B981")
	clrEvAmber = lipgloss.Color("#D97706")
	clrEvRed   = lipgloss.Color("#EF4444")
	clrPulse   = []lipgloss.Color{
		tui.ColorWarn,
		lipgloss.Color("#F59E0B"),
		lipgloss.Color("#D97706"),
		lipgloss.Color("#F59E0B"),
	}
)

// ── spinner / animation ───────────────────────────────────────────────────────

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// ── step emojis ───────────────────────────────────────────────────────────────

var stepEmojis = map[string]string{
	"reinstall_cleanup": "💥",
	"ensure_ssh_key":    "🔐",
	"host_network":      "🌐",
	"preflight_vmid":    "🔍",
	"template_exists":   "📦",
	"create_vms":        "🖥 ",
	"start_vms":         "▶️ ",
	"wait_ssh":          "🔌",
	"setup_lb":          "⚖️ ",
	"install_k8s":       "☸️ ",
	"init_cp":           "🏗 ",
	"install_cni":       "🔗",
	"join_cps":          "🔄",
	"join_workers":      "👷",
	"wait_nodes":        "⏳",
	"node_meta":         "🏷 ",
	"kubeconfig":        "🔑",
	"kubeconfig_pve":    "📤",
	"helm_pve":          "⎈ ",
	"inventory":         "📋",
}

// ── celebration screen ────────────────────────────────────────────────────────

// celebrationPalette cycles across the logo lines to create a colour-wave effect.
// Uses proxkube brand colours (indigo / violet).
var celebrationPalette = []lipgloss.Color{
	"#6366f1", // proxkube indigo
	"#818cf8", // lighter indigo
	"#A78BFA", // violet
	"#818cf8",
	"#6366f1",
	"#4F46E5", // deep indigo
	"#818cf8",
	"#A78BFA",
	"#6366f1",
	"#818cf8",
	"#4F46E5",
	"#A78BFA",
	"#818cf8",
}

// proxkubeLogoLines is the "proxKube" ASCII-art block-letter logo in one row.
// All 8 letters side-by-side, 73 chars wide. Uppercase K is the only letter
// with a 6th closing line — the other (lowercase) letters end after 5 lines,
// giving K a visually taller appearance to mark the case boundary.
var proxkubeLogoLines = []string{
	`██████╗  ██████╗   ██████╗  ██╗  ██╗ ██╗  ██╗ ██╗   ██╗ ██████╗  ███████╗`,
	`██╔══██╗ ██╔══██╗ ██╔═══██╗ ╚██╗██╔╝ ██║ ██╔╝ ██║   ██║ ██╔══██╗ ██╔════╝`,
	`██████╔╝ ██████╔╝ ██║   ██║  ╚███╔╝  █████╔╝  ██║   ██║ ██████╔╝ █████╗  `,
	`██╔═══╝  ██╔══██╗ ██║   ██║  ██╔██╗  ██╔═██╗  ██║   ██║ ██╔══██╗ ██╔══╝  `,
	`██║      ██║  ██║ ╚██████╔╝ ██╔╝ ██╗ ██║  ██╗ ╚██████╔╝ ██████╔╝ ███████╗`,
	`                                     ╚═╝  ╚═╝                              `,
}

func stepEmoji(id string) string {
	if e, ok := stepEmojis[id]; ok {
		return e
	}
	return "  "
}

// ── model types ───────────────────────────────────────────────────────────────

type tuiStepState struct {
	ID      string
	Name    string
	Status  string // pending | running | done | failed
	Elapsed time.Duration
}

type installerModel struct {
	steps             []tuiStepState
	events            []string
	currentStep       int
	startedAt         time.Time
	done              bool
	statePath         string
	configPath        string
	kubeconfigPath    string
	width             int
	height            int
	spinnerFrame      int  // unbounded; apply % len() at use site
	eventOffset       int  // top line shown in events viewport
	userScrolled      bool // true = user manually scrolled; pause auto-scroll
	celebrationReveal int  // increments each tick after done, drives the reveal animation
}

// ── tea messages ──────────────────────────────────────────────────────────────

type tickMsg time.Time

type headerMsg struct {
	configPath string
	debug      bool
	trace      bool
}
type stepStartMsg struct {
	idx     int
	total   int
	id      string
	name    string
	timeout time.Duration
}
type stepEventMsg string
type stepDoneMsg struct {
	name    string
	elapsed time.Duration
}
type stepFailedMsg struct {
	name    string
	elapsed time.Duration
	err     error
}
type doneMsg struct {
	statePath      string
	kubeconfigPath string
}

// ── Init ──────────────────────────────────────────────────────────────────────

func (m installerModel) Init() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// ── helpers ───────────────────────────────────────────────────────────────────

// visW returns the visible (printable) width of a string, stripping ANSI codes.
func visW(s string) int {
	// Use lipgloss to strip ANSI, then measure with runewidth
	stripped := stripANSI(s)
	return rw.StringWidth(stripped)
}

// skipOSCSequence advances i past an OSC escape sequence starting at s[i] (\x1b]).
// Returns the new index after the sequence terminator (BEL or ST).
func skipOSCSequence(s string, i int) int {
	for i < len(s) && s[i] != '\a' && !(i+1 < len(s) && s[i] == '\x1b' && s[i+1] == '\\') {
		i++
	}
	if i < len(s) {
		i++
	}
	return i
}

// stripANSI removes ANSI escape sequences from a string.
func stripANSI(s string) string {
	var b strings.Builder
	inSeq := false
	for i := 0; i < len(s); {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			inSeq = true
			i += 2
			continue
		}
		if inSeq {
			if (s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z') {
				inSeq = false
			}
			i++
			continue
		}
		// also strip OSC sequences starting with \x1b]
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == ']' {
			i = skipOSCSequence(s, i)
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// strWrapLines splits s into lines of at most maxWidth display-width, breaking at
// spaces where possible. Used to show full error messages without truncation.
func strWrapLines(s string, maxWidth int) []string {
	if maxWidth <= 0 {
		return []string{s}
	}
	var lines []string
	for rw.StringWidth(s) > maxWidth {
		// Find the last space within maxWidth display-width characters.
		var b strings.Builder
		w := 0
		lastSpacePos := -1
		lastSpaceWidth := 0
		for _, r := range s {
			rw2 := rw.RuneWidth(r)
			if w+rw2 > maxWidth {
				break
			}
			if r == ' ' {
				lastSpacePos = b.Len()
				lastSpaceWidth = w
			}
			b.WriteRune(r)
			w += rw2
		}
		_ = lastSpaceWidth
		if lastSpacePos > 0 {
			lines = append(lines, s[:lastSpacePos])
			s = strings.TrimPrefix(s[lastSpacePos:], " ")
		} else {
			// No space found — hard-break at maxWidth width.
			lines = append(lines, b.String())
			s = s[len(b.String()):]
		}
	}
	if s != "" {
		lines = append(lines, s)
	}
	return lines
}

func strTrunc(s string, maxWidth int) string {
	if rw.StringWidth(s) <= maxWidth {
		return s
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw2 := rw.RuneWidth(r)
		if w+rw2 > maxWidth-1 {
			break
		}
		b.WriteRune(r)
		w += rw2
	}
	b.WriteRune('…')
	return b.String()
}

// hardBreakWord splits a single word that exceeds maxWidth into output lines,
// appending complete chunks to out and returning the partial chunk in cur/curW.
func hardBreakWord(word string, maxWidth int, out []string, cur *strings.Builder, curW *int) []string {
	if *curW > 0 {
		out = append(out, cur.String())
		cur.Reset()
		*curW = 0
	}
	var runeBuf strings.Builder
	rwCount := 0
	for _, r := range word {
		rr := rw.RuneWidth(r)
		if rwCount+rr > maxWidth {
			out = append(out, runeBuf.String())
			runeBuf.Reset()
			rwCount = 0
		}
		runeBuf.WriteRune(r)
		rwCount += rr
	}
	if rwCount > 0 {
		cur.WriteString(runeBuf.String())
		*curW = rwCount
	}
	return out
}

// applyScrollKey adjusts scroll by the standard vi/arrow/page scroll keys.
// total is the number of content lines; vis is the visible window height.
// Returns the new scroll position clamped to [0, max(0, total-vis)].
func applyScrollKey(key string, scroll, total, vis int) int {
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch key {
	case "up", "k":
		if scroll > 0 {
			scroll--
		}
	case "down", "j":
		if scroll < maxScroll {
			scroll++
		}
	case "g", "home":
		scroll = 0
	case "G", "end":
		scroll = maxScroll
	case "pgup":
		scroll -= vis
		if scroll < 0 {
			scroll = 0
		}
	case "pgdown":
		scroll += vis
		if scroll > maxScroll {
			scroll = maxScroll
		}
	}
	return scroll
}

// wrapToWidth wraps s into display lines, each at most maxWidth columns wide.
// Breaks at whitespace where possible; hard-breaks overlong words. Existing
// newlines in s are preserved as explicit line breaks.
func wrapToWidth(s string, maxWidth int) []string {
	if maxWidth < 1 {
		maxWidth = 1
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		if para == "" {
			out = append(out, "")
			continue
		}
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		var cur strings.Builder
		curW := 0
		flush := func() {
			out = append(out, cur.String())
			cur.Reset()
			curW = 0
		}
		for _, word := range words {
			wW := rw.StringWidth(word)
			// word alone longer than maxWidth: hard-break it
			if wW > maxWidth {
				out = hardBreakWord(word, maxWidth, out, &cur, &curW)
				continue
			}
			if curW == 0 {
				cur.WriteString(word)
				curW = wW
				continue
			}
			if curW+1+wW > maxWidth {
				flush()
				cur.WriteString(word)
				curW = wW
				continue
			}
			cur.WriteByte(' ')
			cur.WriteString(word)
			curW += 1 + wW
		}
		if curW > 0 {
			flush()
		}
	}
	return out
}

func configBaseName(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		path = path[i+1:]
	}
	return strings.TrimSuffix(path, ".env")
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}
