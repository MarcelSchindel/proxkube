package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type oidcSubState int

const (
	oidcLoading          oidcSubState = iota
	oidcMenu                          // choose what to do
	oidcInputIssuer                   // enter OIDC issuer URL
	oidcInputClient                   // enter client ID
	oidcConfirmAPIServer              // confirm patching kube-apiserver
	oidcConfirmAuthentik              // confirm Authentik-only provider setup
	oidcRunning
	oidcOutput
)

// oidcMode tracks which action was chosen in the menu.
type oidcMode int

const (
	oidcModeAPIServer oidcMode = iota // only patch kube-apiserver OIDC flags
	oidcModeAuthentik                 // only create Authentik OAuth2 provider
	oidcModeBoth                      // create provider, then patch apiserver
)

// ── model ─────────────────────────────────────────────────────────────────────

type oidcUIModel struct {
	cfg          runtimeConfig
	sub          oidcSubState
	width        int
	height       int
	spinFrame    int
	prereq       oidcPrereqResult
	prereqErr    error
	menuCursor   int
	mode         oidcMode
	issuerURL    string
	clientID     string
	liveLines    []string
	streamReader tea.Cmd
	outTitle     string
	outErr       error
	scroll       int
	backToMenu   bool
}

func newOIDCUIModel(cfg runtimeConfig) oidcUIModel {
	return oidcUIModel{cfg: cfg, sub: oidcLoading, clientID: "kubernetes"}
}

// ── messages ──────────────────────────────────────────────────────────────────

type oidcPrereqMsg struct {
	result oidcPrereqResult
	err    error
}

type oidcLiveLineMsg string

type oidcDoneMsg struct {
	err error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m oidcUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		r, err := checkOIDCPrereqs(cfg)
		return oidcPrereqMsg{result: r, err: err}
	}
}

func oidcRunAPIServerCmd(cfg runtimeConfig, issuerURL, clientID string) tea.Cmd {
	lineCh := make(chan string, 64)
	doneCh := make(chan error, 1)
	go func() {
		err := configureKubeAPIServerOIDC(cfg, issuerURL, clientID, "", func(l string) { lineCh <- l })
		close(lineCh)
		doneCh <- err
	}()
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return oidcLiveLineMsg(l)
		}
		return oidcDoneMsg{err: <-doneCh}
	}
}

func oidcRunAuthentikCmd(cfg runtimeConfig) tea.Cmd {
	lineCh := make(chan string, 64)
	doneCh := make(chan error, 1)
	go func() {
		cID, cSecret, err := createAuthentikOIDCProvider(cfg, func(l string) { lineCh <- l })
		if err == nil {
			lineCh <- ""
			lineCh <- "✓ Authentik OAuth2 Provider ready"
			lineCh <- fmt.Sprintf("  client_id     : %s", cID)
			if cSecret != "" {
				lineCh <- fmt.Sprintf("  client_secret : %s", cSecret)
				lineCh <- "  ⚠ Save this secret — it will not be shown again"
			}
			lineCh <- ""
			lineCh <- "Next: use 'Configure kube-apiserver' with this issuer URL and client ID."
		}
		close(lineCh)
		doneCh <- err
	}()
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return oidcLiveLineMsg(l)
		}
		return oidcDoneMsg{err: <-doneCh}
	}
}

func oidcRunBothCmd(cfg runtimeConfig, issuerURL, clientID string) tea.Cmd {
	lineCh := make(chan string, 64)
	doneCh := make(chan error, 1)
	go func() {
		logPath := oidcLogPath(cfg)
		logF, _ := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		secret := "" // shown once, never written to the log
		emit := func(l string) {
			lineCh <- l
			if logF != nil {
				if secret != "" {
					l = strings.ReplaceAll(l, secret, "********")
				}
				fmt.Fprintln(logF, l)
			}
		}
		if logF != nil {
			fmt.Fprintf(logF, "# proxkube OIDC setup — %s\n\n", time.Now().Format(time.RFC3339))
			defer logF.Close()
		}

		emit("Step 1/2 — Creating Authentik OAuth2 provider…")
		cID, cSecret, err := createAuthentikOIDCProvider(cfg, func(l string) { emit(l) })
		secret = cSecret
		if err != nil {
			emit("⚠ Authentik setup failed: " + err.Error())
			emit("  Continuing with provided client ID…")
		} else {
			clientID = cID
			emit(fmt.Sprintf("  client_id     : %s", cID))
			if cSecret != "" {
				emit(fmt.Sprintf("  client_secret : %s", cSecret))
				emit("  ⚠ Save this secret — it will not be shown again")
			}
		}
		emit("")
		emit("Step 2/2 — Patching kube-apiserver…")
		err = configureKubeAPIServerOIDC(cfg, issuerURL, clientID, cSecret, func(l string) { emit(l) })
		if logF != nil {
			emit(fmt.Sprintf("\n# Log written to: %s", logPath))
		}
		close(lineCh)
		doneCh <- err
	}()
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return oidcLiveLineMsg(l)
		}
		return oidcDoneMsg{err: <-doneCh}
	}
}

func oidcLogPath(cfg runtimeConfig) string {
	dir := cfg.LogDir
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".proxkube", "logs")
	}
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "oidc-setup.log")
}

// ── update ────────────────────────────────────────────────────────────────────

func (m oidcUIModel) update(msg tea.Msg) (oidcUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case oidcPrereqMsg:
		m.prereq = msg.result
		m.prereqErr = msg.err
		if m.prereq.SuggestedIssuer != "" {
			m.issuerURL = m.prereq.SuggestedIssuer
		}
		if m.prereq.SuggestedClientID != "" {
			m.clientID = m.prereq.SuggestedClientID
		}
		if m.prereq.AuthentikInstalled {
			m.sub = oidcMenu
		} else {
			// Authentik not present: only apiserver option available, skip menu
			m.mode = oidcModeAPIServer
			m.sub = oidcInputIssuer
		}

	case oidcLiveLineMsg:
		m.liveLines = append(m.liveLines, string(msg))
		if m.streamReader != nil {
			return m, m.streamReader
		}

	case oidcDoneMsg:
		m.streamReader = nil
		m.outErr = msg.err
		if msg.err != nil {
			m.outTitle = "Failed"
		} else {
			switch m.mode {
			case oidcModeAuthentik:
				m.outTitle = "Authentik Provider Created"
			case oidcModeAPIServer:
				m.outTitle = "kube-apiserver Configured"
			default:
				m.outTitle = "OIDC Setup Complete"
			}
		}
		m.scroll = 0
		m.sub = oidcOutput

	case tea.KeyMsg:
		return m.handleKeyMsg(msg)
	}
	return m, nil
}

func (m oidcUIModel) handleKeyMsg(msg tea.KeyMsg) (oidcUIModel, tea.Cmd) {
	switch m.sub {
	case oidcLoading:
		if msg.String() == "ctrl+c" || msg.String() == "esc" {
			m.backToMenu = true
		}
	case oidcMenu:
		return m.handleMenuKey(msg)
	case oidcInputIssuer:
		return m.handleIssuerKey(msg)
	case oidcInputClient:
		return m.handleClientKey(msg)
	case oidcConfirmAPIServer:
		return m.handleConfirmAPIServerKey(msg)
	case oidcConfirmAuthentik:
		return m.handleConfirmAuthentikKey(msg)
	case oidcRunning:
		// no-op
	case oidcOutput:
		return m.handleOutputKey(msg)
	}
	return m, nil
}

func (m oidcUIModel) handleConfirmAPIServerKey(msg tea.KeyMsg) (oidcUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "n", "N":
		m.sub = oidcInputIssuer
	case "y", "Y", "enter":
		m.sub = oidcRunning
		m.liveLines = nil
		m.outTitle = "Patching kube-apiserver…"
		if m.mode == oidcModeBoth {
			m.outTitle = "OIDC setup in progress…"
			m.streamReader = oidcRunBothCmd(m.cfg, m.issuerURL, m.clientID)
		} else {
			m.streamReader = oidcRunAPIServerCmd(m.cfg, m.issuerURL, m.clientID)
		}
		return m, m.streamReader
	}
	return m, nil
}

func (m oidcUIModel) handleConfirmAuthentikKey(msg tea.KeyMsg) (oidcUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "n", "N":
		m.sub = oidcMenu
	case "y", "Y", "enter":
		m.sub = oidcRunning
		m.liveLines = nil
		m.outTitle = "Creating Authentik provider…"
		m.streamReader = oidcRunAuthentikCmd(m.cfg)
		return m, m.streamReader
	}
	return m, nil
}

func (m oidcUIModel) handleOutputKey(msg tea.KeyMsg) (oidcUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "enter":
		m.backToMenu = true
		return m, nil
	}
	m.handleOutputScroll(msg)
	return m, nil
}

func (m oidcUIModel) handleMenuKey(msg tea.KeyMsg) (oidcUIModel, tea.Cmd) {
	numOptions := 3 // all three when Authentik is present
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "up", "k":
		if m.menuCursor > 0 {
			m.menuCursor--
		}
	case "down", "j":
		if m.menuCursor < numOptions-1 {
			m.menuCursor++
		}
	case "enter", " ":
		switch m.menuCursor {
		case 0: // Configure kube-apiserver
			m.mode = oidcModeAPIServer
			m.sub = oidcInputIssuer
		case 1: // Create Authentik provider
			m.mode = oidcModeAuthentik
			m.sub = oidcConfirmAuthentik
		case 2: // Both
			m.mode = oidcModeBoth
			m.sub = oidcInputIssuer
		}
	}
	return m, nil
}

func (m oidcUIModel) handleIssuerKey(msg tea.KeyMsg) (oidcUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q":
		m.backToMenu = true
	case "esc", "backspace":
		if m.prereq.AuthentikInstalled {
			m.sub = oidcMenu
		} else {
			m.backToMenu = true
		}
	case "enter":
		if strings.TrimSpace(m.issuerURL) != "" {
			m.sub = oidcInputClient
		}
	default:
		if msg.Type == tea.KeyBackspace {
			if len(m.issuerURL) > 0 {
				m.issuerURL = m.issuerURL[:len(m.issuerURL)-1]
			}
		} else {
			for _, r := range msg.String() {
				if !unicode.IsControl(r) {
					m.issuerURL += string(r)
				}
			}
		}
	}
	return m, nil
}

func (m oidcUIModel) handleClientKey(msg tea.KeyMsg) (oidcUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q":
		m.backToMenu = true
	case "esc", "backspace":
		if m.clientID == "" {
			m.sub = oidcInputIssuer
		} else {
			m.clientID = m.clientID[:len(m.clientID)-1]
		}
	case "enter":
		if strings.TrimSpace(m.clientID) != "" {
			m.sub = oidcConfirmAPIServer
		}
	default:
		if msg.Type == tea.KeyBackspace {
			if len(m.clientID) > 0 {
				m.clientID = m.clientID[:len(m.clientID)-1]
			}
		} else {
			for _, r := range msg.String() {
				if !unicode.IsControl(r) {
					m.clientID += string(r)
				}
			}
		}
	}
	return m, nil
}

func (m *oidcUIModel) handleOutputScroll(msg tea.KeyMsg) {
	vis := m.visLines()
	total := len(m.buildOutputLines(m.innerWidth()))
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "up", "k":
		if m.scroll > 0 {
			m.scroll--
		}
	case "down", "j":
		if m.scroll < maxScroll {
			m.scroll++
		}
	case "g", "home":
		m.scroll = 0
	case "G", "end":
		m.scroll = maxScroll
	}
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m oidcUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m oidcUIModel) visLines() int {
	h := m.height
	if h < 12 {
		h = 12
	}
	v := h - 6
	if v < 1 {
		v = 1
	}
	return v
}

func (m oidcUIModel) buildOutputLines(inner int) []string {
	var lines []string
	if m.outErr != nil {
		lines = append(lines, "  "+etcdRedStyle.Render("✗  "+m.outTitle))
		for _, wl := range wrapToWidth(m.outErr.Error(), inner) {
			lines = append(lines, "  "+etcdDimStyle.Render(wl))
		}
		lines = append(lines, "")
	} else {
		lines = append(lines, "  "+etcdGreenStyle.Render("✓  "+m.outTitle))
		lines = append(lines, "")
	}
	for _, l := range m.liveLines {
		for _, wl := range wrapToWidth(l, inner) {
			lines = append(lines, "  "+etcdMutedStyle.Render(wl))
		}
	}
	return lines
}

func (m oidcUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	inner := w - 4
	title := etcdTitleStyle.Render("  🔑  OIDC Integration — " + m.cfg.ClusterName)
	border := etcdDimStyle.Render("  " + strings.Repeat("─", inner))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case oidcLoading:
		spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
		lines = append(lines, "  "+etcdAmberStyle.Render(spin)+"  "+
			etcdMutedStyle.Render("Checking prerequisites…"))

	case oidcMenu:
		lines = append(lines, m.viewMenu(inner)...)

	case oidcInputIssuer:
		lines = append(lines,
			"  "+etcdHeaderStyle.Render("OIDC Issuer URL"),
			"  "+etcdDimStyle.Render("e.g. https://auth.example.com/application/o/kubernetes/"),
			"",
			"  → "+etcdAmberStyle.Render(m.issuerURL)+"█",
		)

	case oidcInputClient:
		lines = append(lines,
			"  "+etcdHeaderStyle.Render("OIDC Client ID"),
			"  "+etcdDimStyle.Render("Must match the Authentik application slug (default: kubernetes)"),
			"",
			"  → "+etcdAmberStyle.Render(m.clientID)+"█",
		)

	case oidcConfirmAPIServer:
		lines = append(lines, m.viewConfirmAPIServer(inner)...)

	case oidcConfirmAuthentik:
		lines = append(lines, m.viewConfirmAuthentik()...)

	case oidcRunning:
		lines = append(lines, m.viewRunning(inner)...)

	case oidcOutput:
		lines = append(lines, m.viewOutput(inner)...)
	}

	hint := ""
	switch m.sub {
	case oidcMenu:
		hint = "↑↓ / j k  select    enter  choose    esc  back"
	case oidcInputIssuer:
		hint = "type URL    enter  next    esc  back"
	case oidcInputClient:
		hint = "type client ID    enter  next    esc  back"
	case oidcConfirmAPIServer, oidcConfirmAuthentik:
		hint = "y  confirm    n / esc  back"
	case oidcOutput:
		hint = "↑↓ / j k  scroll    enter / esc  back"
	}
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+etcdDimStyle.Render(hint))
	}
	return strings.Join(lines, "\n")
}

func (m oidcUIModel) viewMenu(inner int) []string {
	type option struct {
		icon string
		name string
		desc string
	}
	options := []option{
		{"🔧", "Configure kube-apiserver",
			"Add --oidc-* flags to the API server manifest"},
		{"🔐", "Create Authentik OIDC Provider",
			"Create OAuth2 provider + application in Authentik via kubectl exec"},
		{"🔄", "Both",
			"Create Authentik provider, then configure kube-apiserver"},
	}

	var lines []string
	lines = append(lines,
		"  "+etcdHeaderStyle.Render("OIDC Integration"),
		"",
		"  "+etcdMutedStyle.Render(fmt.Sprintf("Authentik : %s", etcdGreenStyle.Render("installed ✓"))),
		"",
	)
	for i, opt := range options {
		row := fmt.Sprintf("%s  %-34s  %s", opt.icon, opt.name, etcdDimStyle.Render(opt.desc))
		if i == m.menuCursor {
			lines = append(lines, "  "+etcdAmberStyle.Render("▶ "+row))
		} else {
			lines = append(lines, "  "+etcdMutedStyle.Render("  "+row))
		}
	}
	_ = wrapToWidth("", inner)
	return lines
}

func (m oidcUIModel) viewConfirmAPIServer(inner int) []string {
	modeLabel := "Configure kube-apiserver"
	if m.mode == oidcModeBoth {
		modeLabel = "Create Authentik provider + configure kube-apiserver"
	}
	lines := []string{
		"  " + etcdHeaderStyle.Render("Confirm: "+modeLabel),
		"",
		"  " + etcdMutedStyle.Render("Issuer URL  : ") + etcdAmberStyle.Render(m.issuerURL),
		"  " + etcdMutedStyle.Render("Client ID   : ") + etcdAmberStyle.Render(m.clientID),
		"",
		"  " + etcdAmberStyle.Render("Will patch /etc/kubernetes/manifests/kube-apiserver.yaml on all CPs"),
		"  " + etcdAmberStyle.Render("and wait for the API server to reload (~30s per CP)."),
		"",
		"  " + etcdAmberStyle.Render("Press y to confirm, n or esc to cancel."),
	}
	_ = wrapToWidth("", inner)
	return lines
}

func (m oidcUIModel) viewRunning(inner int) []string {
	spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
	vis := m.visLines() - 2
	if vis < 1 {
		vis = 1
	}
	var rendered []string
	for _, l := range m.liveLines {
		for _, wl := range wrapToWidth(l, inner) {
			rendered = append(rendered, "  "+etcdMutedStyle.Render(wl))
		}
	}
	start := 0
	if len(rendered) > vis {
		start = len(rendered) - vis
	}
	lines := make([]string, 0, 2+(len(rendered)-start))
	lines = append(lines,
		"  "+etcdAmberStyle.Render(spin)+"  "+etcdAmberStyle.Render(m.outTitle),
		"",
	)
	return append(lines, rendered[start:]...)
}

func (m oidcUIModel) viewOutput(inner int) []string {
	outLines := m.buildOutputLines(inner)
	vis := m.visLines()
	total := len(outLines)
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
	return outLines[scroll:end]
}

func (m oidcUIModel) viewConfirmAuthentik() []string {
	return []string{
		"  " + etcdHeaderStyle.Render("Confirm: Create Authentik OIDC Provider"),
		"",
		"  " + etcdMutedStyle.Render("Will create (or update) in Authentik:"),
		"  " + etcdMutedStyle.Render("  • OAuth2/OIDC Provider   name=kubernetes"),
		"  " + etcdMutedStyle.Render("  • Application            slug=kubernetes"),
		"",
		"  " + etcdAmberStyle.Render("Uses kubectl exec → authentik-server pod (Django shell)."),
		"  " + etcdAmberStyle.Render("The client_secret will be printed — save it before closing."),
		"",
		"  " + etcdAmberStyle.Render("Press y to confirm, n or esc to cancel."),
	}
}
