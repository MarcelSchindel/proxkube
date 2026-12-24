package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
	"rsc.io/qr"

	"github.com/MarcelSchindel/proxkube/internal/nautik"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type nautikQRSubState int

const (
	nqLoading nautikQRSubState = iota
	nqContextPicker
	nqViewing
	nqError
)

const (
	nautikPairingTTL = 15 * time.Minute
)

// ── model ─────────────────────────────────────────────────────────────────────

type nautikQRUIModel struct {
	cfg        runtimeConfig
	sub        nautikQRSubState
	width      int
	height     int
	spinFrame  int
	backToMenu bool

	kcPath   string
	contexts []string
	cursor   int

	// rendered state
	selectedCtx  string
	shortURL     string
	deeplink     string
	qrLines      []string
	payloadSize  int
	deeplinkSize int
	fallbackFile string
	pairing      *clusterPairing

	err error
}

func newNautikQRUIModel(cfg runtimeConfig) nautikQRUIModel {
	return nautikQRUIModel{cfg: cfg, sub: nqLoading}
}

// cleanup stops any active pairing server. Safe to call multiple times.
func (m *nautikQRUIModel) cleanup() {
	if m.pairing != nil {
		m.pairing.Stop()
		m.pairing = nil
	}
}

// ── messages ──────────────────────────────────────────────────────────────────

type nautikQRLoadedMsg struct {
	kcPath   string
	contexts []string
	current  string
	err      error
}

type nautikQRRenderedMsg struct {
	ctx          string
	shortURL     string
	deeplink     string
	qrLines      []string
	payloadSize  int
	deeplinkSize int
	fallbackFile string
	pairing      *clusterPairing
	err          error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m nautikQRUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		path := cfg.KubeconfigPath
		if path == "" {
			return nautikQRLoadedMsg{err: fmt.Errorf("no kubeconfig path configured")}
		}
		if _, err := os.Stat(path); err != nil {
			return nautikQRLoadedMsg{err: fmt.Errorf("kubeconfig not found: %s", path)}
		}
		cfgAPI, err := clientcmd.LoadFromFile(path)
		if err != nil {
			return nautikQRLoadedMsg{err: fmt.Errorf("parse kubeconfig: %w", err)}
		}
		names := make([]string, 0, len(cfgAPI.Contexts))
		for n := range cfgAPI.Contexts {
			names = append(names, n)
		}
		sort.Strings(names)
		return nautikQRLoadedMsg{kcPath: path, contexts: names, current: cfgAPI.CurrentContext}
	}
}

func (m nautikQRUIModel) renderCmd(ctx string) tea.Cmd {
	cfg := m.cfg
	path := m.kcPath
	return func() tea.Msg {
		msg := buildNautikRendering(cfg, path, ctx)
		msg.ctx = ctx
		return msg
	}
}

// buildNautikRendering prepares everything needed for the view: loads the
// kubeconfig, starts the local pairing HTTP server, and encodes its short URL
// as a QR. On QR failure (shouldn't happen — short URL fits easily), also
// writes the kubeconfig to a tmp file as an AirDrop fallback.
func buildNautikRendering(cfg runtimeConfig, kcPath, ctx string) nautikQRRenderedMsg {
	cfgAPI, err := clientcmd.LoadFromFile(kcPath)
	if err != nil {
		return nautikQRRenderedMsg{err: fmt.Errorf("load kubeconfig: %w", err)}
	}
	if _, ok := cfgAPI.Contexts[ctx]; !ok {
		return nautikQRRenderedMsg{err: fmt.Errorf("context %q not found in kubeconfig", ctx)}
	}
	cfgAPI.CurrentContext = ctx

	// Rewrite API server URL to a Tailnet MagicDNS hostname so the kubeconfig
	// Nautik imports is reachable from the iPhone. kubeadm kubeconfigs point
	// at a LAN-internal control-plane IP (e.g. 10.10.10.198:6443), which times
	// out over cellular. proxkube provisions a persistent LoadBalancer Service
	// `proxkube-k8s-api` that the Tailscale Operator exposes on the tailnet,
	// with manual Endpoints forwarding to the real apiserver IP.
	currentCluster := cfgAPI.Contexts[ctx].Cluster
	clusterInfo := cfgAPI.Clusters[currentCluster]
	if clusterInfo == nil {
		return nautikQRRenderedMsg{err: fmt.Errorf("cluster %q not found in kubeconfig", currentCluster)}
	}
	serverURL, perr := url.Parse(clusterInfo.Server)
	if perr != nil {
		return nautikQRRenderedMsg{err: fmt.Errorf("parse server URL %q: %w", clusterInfo.Server, perr)}
	}
	backendHost, backendPortStr, serr := net.SplitHostPort(serverURL.Host)
	if serr != nil {
		backendHost = serverURL.Host
		backendPortStr = "443"
	}
	backendPort, _ := strconv.Atoi(backendPortStr)
	if backendPort == 0 {
		backendPort = 443
	}
	k8sClient, kerr := newKubernetesClient(cfg)
	if kerr != nil {
		return nautikQRRenderedMsg{err: fmt.Errorf("kubernetes client: %w", kerr)}
	}
	apiCtx, cancelAPI := context.WithTimeout(context.Background(), tailnetReadyTimeout+15*time.Second)
	defer cancelAPI()
	apiHost, aerr := ensureAPITailnetService(apiCtx, k8sClient, cfg, backendHost, int32(backendPort))
	if aerr != nil {
		return nautikQRRenderedMsg{err: fmt.Errorf("expose API on tailnet: %w", aerr)}
	}
	clusterInfo.Server = fmt.Sprintf("https://%s:%d", apiHost, apiTailnetPort)
	// Drop the original cluster CA: with InsecureSkipTLSVerify the CA is
	// unused for the TLS handshake (Nautik connects to the Tailscale
	// hostname whose SAN won't match the apiserver cert anyway), and
	// removing it shrinks the deeplink by ~1.8 KB — staying well below
	// any iOS URL-scheme size limits. Bearer-token auth is self-contained
	// and does not need the CA.
	clusterInfo.CertificateAuthority = ""
	clusterInfo.CertificateAuthorityData = nil
	clusterInfo.InsecureSkipTLSVerify = true

	if err := api.MinifyConfig(cfgAPI); err != nil {
		return nautikQRRenderedMsg{err: fmt.Errorf("minify kubeconfig: %w", err)}
	}

	// Replace the kubeadm cluster-admin client cert/key auth with a
	// long-lived ServiceAccount bearer token. Nautik's auto-import URL
	// handler (per the developer's own list of supported schemes) covers
	// Bearer Token cleanly; cert+key auth via deeplink appears not to be
	// supported in the current app build. The token grants cluster-admin
	// (ClusterRoleBinding created on demand) so capabilities match the
	// previous cert-based flow exactly.
	saCtx, cancelSA := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancelSA()
	token, terr := nautik.EnsureNautikServiceAccountToken(saCtx, k8sClient)
	if terr != nil {
		return nautikQRRenderedMsg{err: fmt.Errorf("provision SA token: %w", terr)}
	}
	curCtx := cfgAPI.Contexts[cfgAPI.CurrentContext]
	if curCtx == nil {
		return nautikQRRenderedMsg{err: fmt.Errorf("no current context after minify")}
	}
	authInfo := api.NewAuthInfo()
	authInfo.Token = token
	cfgAPI.AuthInfos = map[string]*api.AuthInfo{curCtx.AuthInfo: authInfo}

	yamlBytes, err := clientcmd.Write(*cfgAPI)
	if err != nil {
		return nautikQRRenderedMsg{err: fmt.Errorf("serialize kubeconfig: %w", err)}
	}

	// Nautik's URL handler currently accepts only standard base64 ('+' / '/');
	// URL-safe base64 ('-' / '_') is rejected outright (per Nautik dev).
	// Only '+' and '/' need percent-escaping (browsers/iOS query parsers
	// otherwise turn '+' into a space). The '=' padding must stay raw —
	// url.QueryEscape would also escape it to '%3D', which Nautik does not
	// percent-decode, causing a silent decode failure inside the app.
	b64 := base64.StdEncoding.EncodeToString(yamlBytes)
	escaped := strings.NewReplacer("+", "%2B", "/", "%2F").Replace(b64)
	deeplink := "nautik://import?kubeconfig=" + escaped

	pairing, err := startClusterPairing(cfg, yamlBytes, deeplink)
	if err != nil {
		// Degrade to file-save fallback so the user still has a way forward.
		fallback := filepath.Join(os.TempDir(), fmt.Sprintf("nautik-%s.kubeconfig", sanitizeFilename(ctx)))
		if werr := os.WriteFile(fallback, yamlBytes, 0o600); werr == nil {
			return nautikQRRenderedMsg{
				deeplink:     deeplink,
				deeplinkSize: len(deeplink),
				fallbackFile: fallback,
				err:          fmt.Errorf("pairing server unavailable: %w", err),
			}
		}
		return nautikQRRenderedMsg{
			deeplink:     deeplink,
			deeplinkSize: len(deeplink),
			err:          fmt.Errorf("pairing server unavailable: %w", err),
		}
	}

	// Encode the short Tailscale URL (not the full deeplink) so the QR
	// stays compact and easy to scan. iOS Camera opens the URL in Safari,
	// which auto-redirects into Nautik via the HTML page's <a href>. With
	// recent Nautik builds (Elias's empty-state fix) that path triggers
	// the import flow reliably without size-hungry deeplink encoding in
	// the QR itself.
	code, qerr := qr.Encode(pairing.ShortURL, qr.M)
	if qerr != nil {
		pairing.Stop()
		return nautikQRRenderedMsg{
			deeplink:     deeplink,
			deeplinkSize: len(deeplink),
			err:          fmt.Errorf("encode QR: %w", qerr),
		}
	}

	return nautikQRRenderedMsg{
		shortURL:     pairing.ShortURL,
		deeplink:     deeplink,
		qrLines:      renderQRHalfBlocks(code),
		payloadSize:  len(pairing.ShortURL),
		deeplinkSize: len(deeplink),
		pairing:      pairing,
	}
}

// ── helpers ───────────────────────────────────────────────────────────────────

func openInFinderCmd(path string) tea.Cmd {
	return func() tea.Msg {
		switch runtime.GOOS {
		case "darwin":
			_ = exec.Command("open", "-R", path).Run()
		case "linux":
			_ = exec.Command("xdg-open", filepath.Dir(path)).Run()
		}
		return nil
	}
}

func sanitizeFilename(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		return "cluster"
	}
	return b.String()
}

// renderQRHalfBlocks emits the QR as inverted unicode half-blocks so an iPhone
// camera on a dark terminal reads it as a standard QR (phones auto-invert).
// A 2-module white quiet zone is drawn around the code. 1 char encodes a
// 1×2 module slice — modules render as squares (cell aspect ~1:2).
func renderQRHalfBlocks(code *qr.Code) []string {
	size := code.Size
	quiet := 2
	total := size + 2*quiet

	isSet := func(x, y int) bool {
		if x < quiet || y < quiet || x >= size+quiet || y >= size+quiet {
			return false
		}
		return code.Black(x-quiet, y-quiet)
	}

	var lines []string
	for y := 0; y < total; y += 2 {
		var row strings.Builder
		for x := 0; x < total; x++ {
			top := isSet(x, y)
			bot := false
			if y+1 < total {
				bot = isSet(x, y+1)
			}
			switch {
			case !top && !bot:
				row.WriteString("█")
			case !top && bot:
				row.WriteString("▀")
			case top && !bot:
				row.WriteString("▄")
			default:
				row.WriteString(" ")
			}
		}
		lines = append(lines, row.String())
	}
	return lines
}

// ── update ────────────────────────────────────────────────────────────────────

func (m nautikQRUIModel) update(msg tea.Msg) (nautikQRUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case menuTickMsg:
		m.spinFrame++
	case nautikQRLoadedMsg:
		return m.handleLoadedMsg(msg)
	case nautikQRRenderedMsg:
		return m.handleRenderedMsg(msg)
	case tea.KeyMsg:
		return m.handleKeyMsg(msg)
	}
	return m, nil
}

func (m nautikQRUIModel) handleLoadedMsg(msg nautikQRLoadedMsg) (nautikQRUIModel, tea.Cmd) {
	if msg.err != nil {
		m.err = msg.err
		m.sub = nqError
		return m, nil
	}
	m.kcPath = msg.kcPath
	m.contexts = msg.contexts
	if len(m.contexts) == 0 {
		m.err = fmt.Errorf("no contexts in kubeconfig %s", m.kcPath)
		m.sub = nqError
		return m, nil
	}
	if idx := indexOf(m.contexts, msg.current); idx >= 0 {
		m.cursor = idx
	}
	if len(m.contexts) == 1 {
		m.sub = nqLoading
		return m, m.renderCmd(m.contexts[0])
	}
	m.sub = nqContextPicker
	return m, nil
}

func (m nautikQRUIModel) handleRenderedMsg(msg nautikQRRenderedMsg) (nautikQRUIModel, tea.Cmd) {
	// Always drop any previous pairing before adopting new state.
	m.cleanup()
	if msg.err != nil {
		m.err = msg.err
		m.deeplink = msg.deeplink
		m.payloadSize = 0
		m.deeplinkSize = msg.deeplinkSize
		m.fallbackFile = msg.fallbackFile
		m.selectedCtx = msg.ctx
		m.sub = nqError
		return m, nil
	}
	m.selectedCtx = msg.ctx
	m.shortURL = msg.shortURL
	m.deeplink = msg.deeplink
	m.qrLines = msg.qrLines
	m.payloadSize = msg.payloadSize
	m.deeplinkSize = msg.deeplinkSize
	m.fallbackFile = ""
	m.pairing = msg.pairing
	m.sub = nqViewing
	return m, nil
}

func (m nautikQRUIModel) handleKeyMsg(msg tea.KeyMsg) (nautikQRUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q":
		m.cleanup()
		m.backToMenu = true
		return m, nil
	case "esc", "backspace":
		if m.sub == nqViewing && len(m.contexts) > 1 {
			m.cleanup()
			m.sub = nqContextPicker
			return m, nil
		}
		m.cleanup()
		m.backToMenu = true
		return m, nil
	}
	switch m.sub {
	case nqContextPicker:
		return m.handleContextPickerKey(msg)
	case nqViewing:
		return m.handleViewingKey(msg)
	case nqError:
		return m.handleErrorKey(msg)
	}
	return m, nil
}

func (m nautikQRUIModel) handleContextPickerKey(msg tea.KeyMsg) (nautikQRUIModel, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		} else {
			m.cursor = len(m.contexts) - 1
		}
	case "down", "j":
		if m.cursor < len(m.contexts)-1 {
			m.cursor++
		} else {
			m.cursor = 0
		}
	case "enter", " ":
		m.sub = nqLoading
		return m, m.renderCmd(m.contexts[m.cursor])
	}
	return m, nil
}

func (m nautikQRUIModel) handleViewingKey(msg tea.KeyMsg) (nautikQRUIModel, tea.Cmd) {
	if msg.String() == "r" || msg.String() == "R" {
		m.cleanup()
		m.sub = nqLoading
		return m, m.renderCmd(m.selectedCtx)
	}
	return m, nil
}

func (m nautikQRUIModel) handleErrorKey(msg tea.KeyMsg) (nautikQRUIModel, tea.Cmd) {
	switch msg.String() {
	case "r", "R":
		m.sub = nqLoading
		m.err = nil
		return m, m.loadCmd()
	case "o", "O":
		if m.fallbackFile != "" {
			return m, openInFinderCmd(m.fallbackFile)
		}
	}
	return m, nil
}

func indexOf(s []string, x string) int {
	for i, v := range s {
		if v == x {
			return i
		}
	}
	return -1
}

// ── view ──────────────────────────────────────────────────────────────────────

var (
	nqTitleSt  = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	nqAccentSt = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	nqDimSt    = lipgloss.NewStyle().Foreground(clrDim)
	nqMutedSt  = lipgloss.NewStyle().Foreground(clrMuted)
	nqGreenSt  = lipgloss.NewStyle().Foreground(clrGreen)
	nqRedSt    = lipgloss.NewStyle().Foreground(clrRed)
	nqQRSt     = lipgloss.NewStyle().Foreground(clrWhite)
)

func (m nautikQRUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}

	title := nqTitleSt.Render("  📱  Import to Nautik (iOS / macOS)")
	border := nqDimSt.Render("  " + strings.Repeat("─", w-4))

	var body []string
	switch m.sub {
	case nqLoading:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		body = append(body, "  "+spin+"  "+nqMutedSt.Render("Deploying pairing Pod + Service and waiting for Tailscale operator to assign tailnet hostname (can take ~20–40s)…"))

	case nqContextPicker:
		body = append(body,
			"  "+nqMutedSt.Render("Pick a context to share with Nautik:"),
			"")
		for i, ctx := range m.contexts {
			prefix := "    "
			style := nqMutedSt
			if i == m.cursor {
				prefix = "  " + nqAccentSt.Render("▶") + " "
				style = nqAccentSt
			}
			body = append(body, prefix+style.Render(ctx))
		}
		body = append(body, "",
			"  "+nqDimSt.Render("Source: "+m.kcPath))

	case nqViewing:
		body = append(body, m.renderQRView(w)...)

	case nqError:
		var tagErr *tailscaleTagNotPermittedError
		switch {
		case errors.As(m.err, &tagErr):
			tag := tagErr.Tag
			if tag == "" {
				tag = "tag:k8s"
			}
			body = append(body, "",
				"  "+nqRedSt.Render("✗  Tailscale operator cannot use tag "+tag),
				"",
				"  "+nqMutedSt.Render("Your Tailscale ACL does not authorize the operator's OAuth client to assign"),
				"  "+nqMutedSt.Render(tag+" to created devices, so the pairing Service was not published."),
				"",
				"  "+nqAccentSt.Render("Fix option A — allow the tag in your ACL:"),
				"  "+nqDimSt.Render("  Open https://login.tailscale.com/admin/acls and add to tagOwners:"),
				"  "+nqDimSt.Render(`    "tagOwners": { "`+tag+`": ["autogroup:admin"] }`),
				"",
				"  "+nqAccentSt.Render("Fix option B — point proxkube at a tag you already permit:"),
				"  "+nqDimSt.Render("  Set NAUTIK_TAILSCALE_TAG=tag:<something> in proxkube.env and retry."),
				"",
				"  "+nqDimSt.Render("Operator said: "+tagErr.Detail))
		case errors.Is(m.err, errNoTailscaleOperator):
			body = append(body, "",
				"  "+nqRedSt.Render("✗  Tailscale operator not detected in cluster"),
				"",
				"  "+nqMutedSt.Render("Proxkube expects the Tailscale Kubernetes Operator to expose an ephemeral"),
				"  "+nqMutedSt.Render("pairing Service on your tailnet. No operator Deployment was found in the"),
				"  "+nqMutedSt.Render("tailscale namespace."),
				"",
				"  "+nqAccentSt.Render("Install via proxkube:"),
				"  "+nqDimSt.Render("  · go back to the addon menu and install `tailscale`"),
				"",
				"  "+nqAccentSt.Render("Or install manually:"),
				"  "+nqDimSt.Render("  helm repo add tailscale https://pkgs.tailscale.com/helmcharts"),
				"  "+nqDimSt.Render("  helm upgrade --install tailscale-operator tailscale/tailscale-operator \\"),
				"  "+nqDimSt.Render("    -n tailscale --create-namespace --set oauth.clientId=... --set oauth.clientSecret=..."),
				"",
				"  "+nqAccentSt.Render("On your iPhone / iPad:"),
				"  "+nqDimSt.Render("  · Install Tailscale from the App Store and sign in to the same tailnet."),
				"  "+nqDimSt.Render("  · Toggle Tailscale ON before scanning the QR."))
		default:
			body = append(body, "", "  "+nqRedSt.Render("✗  "+m.err.Error()))
			if m.deeplinkSize > 0 {
				body = append(body, "",
					"  "+nqMutedSt.Render(fmt.Sprintf("Deeplink size: %d bytes.", m.deeplinkSize)))
			}
		}
		if m.fallbackFile != "" {
			body = append(body, "",
				"  "+nqGreenSt.Render("📄  Fallback: kubeconfig saved for AirDrop import"),
				"",
				"  "+nqAccentSt.Render("File: ")+nqTitleSt.Render(m.fallbackFile),
				"",
				"  "+nqMutedSt.Render("1. Open Finder (⌘-Space → Finder) and reveal the file above."),
				"  "+nqMutedSt.Render("2. AirDrop the file to your iPhone / iPad (or share via iMessage to yourself)."),
				"  "+nqMutedSt.Render("3. Tap the file on the device — Nautik picks it up via the kubeconfig UTI."))
		}
	}

	footer := m.footerHint()

	vis := m.height - 4
	for len(body) < vis {
		body = append(body, "")
	}

	out := make([]string, 0, 4+len(body)+2)
	out = append(out, "", title, border, "")
	out = append(out, body...)
	out = append(out, border, footer)
	return strings.Join(out, "\n")
}

func (m nautikQRUIModel) footerHint() string {
	switch m.sub {
	case nqContextPicker:
		return nqDimSt.Render("  ↑↓ / j k  select    enter  confirm    esc  back")
	case nqViewing:
		if len(m.contexts) > 1 {
			return nqDimSt.Render("  r  refresh    esc  back to context picker    q  quit")
		}
		return nqDimSt.Render("  r  refresh    esc  back    q  quit")
	case nqError:
		if m.fallbackFile != "" {
			return nqDimSt.Render("  o  open file in Finder    r  retry    esc  back")
		}
		return nqDimSt.Render("  r  retry    esc  back")
	default:
		return nqDimSt.Render("  esc  back")
	}
}

func (m nautikQRUIModel) renderQRView(w int) []string {
	lines := make([]string, 0, 12+len(m.qrLines))
	header := "  " + nqAccentSt.Render("Context: ") + nqTitleSt.Render(m.selectedCtx)
	lines = append(lines, header,
		"  "+nqMutedSt.Render(fmt.Sprintf("Pairing URL: %d bytes · kubeconfig: %d bytes · TTL: %s",
			m.payloadSize, m.deeplinkSize, nautikPairingTTL)),
		"",
		"  "+nqDimSt.Render("Scan with the iPhone Camera — Safari opens the pairing page on your tailnet"),
		"  "+nqDimSt.Render("and auto-redirects into Nautik via the embedded deeplink. Your iPhone must be"),
		"  "+nqDimSt.Render("on the same tailnet; the kubeconfig never leaves the cluster + tailnet."),
		"")

	for _, ln := range m.qrLines {
		lines = append(lines, "  "+nqQRSt.Render(ln))
	}

	lines = append(lines, "",
		"  "+nqGreenSt.Render("Pairing URL:"),
		"  "+nqAccentSt.Render(m.shortURL),
		"",
		"  "+nqDimSt.Render("Underlying deeplink: ")+nqMutedSt.Render(truncateMiddle(m.deeplink, w-26)))
	_ = w
	return lines
}

func truncateMiddle(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	if maxLen < 10 {
		return s[:maxLen]
	}
	half := (maxLen - 3) / 2
	return s[:half] + "..." + s[len(s)-(maxLen-3-half):]
}
