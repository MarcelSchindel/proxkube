package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"rsc.io/qr"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	"github.com/MarcelSchindel/proxkube/internal/nautik"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_settings.go – the section Settings, without the configuration.

// qrBlock draws a QR code, always black on white: phones read it best.
func qrBlock(text string) ([]string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	lines := renderQRHalfBlocks(code)
	for i, l := range lines {
		lines[i] = ui.Chip(ui.White, ui.Back, l)
	}
	return lines, nil
}

// beside puts text next to a QR code, or below when there is no room.
func qrWith(text string, w int, right func(w int) []string) []string {
	code, err := qrBlock(text)
	if err != nil {
		return append([]string{ui.C(ui.Red, err.Error())}, right(w)...)
	}
	cw := ui.Width(code[0])
	if w < cw+34 {
		return append(append(code, ""), right(w)...)
	}
	return strings.Split(ui.Beside(3, strings.Join(code, "\n"), strings.Join(right(w-cw-3), "\n")), "\n")
}

func steps(w int, list ...string) []string {
	var out []string
	for i, s := range list {
		for j, l := range ui.Wrap(s, w-4) {
			mark := "    "
			if j == 0 {
				mark = ui.B(ui.Soft, fmt.Sprint(i+1)) + "   "
			}
			out = append(out, mark+ui.C(ui.Text, l))
		}
		out = append(out, "")
	}
	return out
}

var openMobile = report("iPhone app", "Looking for its address …", func(cfg runtimeConfig, _ string) (reportData, error) {
	code := pi.MobileAccessCode(cfg)
	if code == "" {
		return reportData{sub: "The cluster in your pocket", keys: []rowAction{{key: "i", label: "install it", do: func() tea.Cmd { return open("job", installAddon("mobile", "the iPhone app")) }}},
			draw: func(w int) []string {
				return ui.Wrap("It is not installed yet. The app shows the state of the cluster and your apps, and you can restart them from your phone. It runs in the cluster and needs Tailscale or a domain.", w)
			}}, nil
	}
	url := pi.MobileURL(cfg)
	if url == "" {
		return reportData{}, errors.New("the app has no address yet. Turn on MagicDNS and HTTPS certificates at https://login.tailscale.com/admin/dns and try again in a minute")
	}
	first := "Turn on Tailscale on the iPhone"
	if pi.MobileUsesDomain(cfg) {
		first = "Scan the code and log in with Authentik when asked"
	}
	return reportData{sub: "Scan it with the camera", plain: true, keys: []rowAction{
		{key: "c", label: "copy the address", do: func() tea.Cmd { return copyText("Address", url) }},
		{key: "n", label: "new access code", do: func() tea.Cmd {
			return openJob(jobSpec{title: "New access code", args: []string{"mobile", "new-code"}, danger: true, ask: "All phones that use the app are logged out and need the new code."})
		}}}, draw: func(w int) []string {
		return qrWith(url, w, func(w int) []string {
			out := []string{ui.C(ui.Dim, "Address"), ui.B(ui.White, url), "", ui.C(ui.Dim, "Access code"), ui.B(ui.White, code), ""}
			return append(out, steps(w, first, "Open the address in Safari, then Share → Add to Home Screen", "Open proxkube from the home screen and enter the access code")...)
		})
	}}, nil
})

var openClaude = report("Claude looks after the cluster", "", func(_ runtimeConfig, path string) (reportData, error) {
	exe, err := os.Executable()
	if err != nil {
		return reportData{}, err
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	cmd := "claude mcp add proxkube -- " + quote(exe) + " mcp --config " + quote(path)
	conf, err := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"proxkube": map[string]any{"command": exe, "args": []string{"mcp", "--config", path}}}}, "", "  ")
	if err != nil {
		return reportData{}, err
	}
	return reportData{sub: "Ask it how the cluster is doing", plain: true, keys: []rowAction{{key: "c", label: "copy for Claude Code", do: func() tea.Cmd { return copyText("Command", cmd) }}, {key: "d", label: "copy for Claude Desktop", do: func() tea.Cmd { return copyText("Settings", string(conf)) }}},
		draw: func(w int) []string {
			out := ui.Wrap("Claude can then look at nodes, apps, logs and checks, and explain what is wrong. It only reads: it cannot change anything from here, and passwords are left out.", w)
			out = append(out, "", ui.B(ui.White, "Claude Code"), ui.C(ui.Dim, "Run this once in a terminal:"))
			for _, l := range ui.Wrap(cmd, w) {
				out = append(out, ui.C(ui.Soft, l))
			}
			out = append(out, "", ui.B(ui.White, "Claude Desktop"), ui.C(ui.Dim, "Put this into claude_desktop_config.json:"))
			for _, l := range strings.Split(string(conf), "\n") {
				out = append(out, ui.C(ui.Soft, ui.Cut(l, w)))
			}
			return out
		}}, nil
})

// ── login for kubectl ─────────────────────────────────────────────────────────

var openOIDC = report("Log in to Kubernetes with Authentik", "Looking for Authentik …", func(cfg runtimeConfig, _ string) (reportData, error) {
	pre, err := checkOIDCPrereqs(cfg)
	if err != nil {
		return reportData{}, err
	}
	d := reportData{sub: "Instead of one shared access for everyone", right: ui.C(ui.Dim, "Authentik is not installed"), draw: func(w int) []string {
		return append(ui.Wrap("Everyone then uses kubectl with their own account, and what they may do depends on their groups. proxkube creates the application in Authentik and tells all control planes about it. Your present access keeps working.", w), "",
			ui.C(ui.Amber, "Kubernetes restarts on one control plane after the other for this."))
	}}
	if pre.AuthentikInstalled {
		d.right = ui.B(ui.Green, "✓ Authentik is there")
	}
	d.keys = []rowAction{{key: "s", label: "set it up", do: func() tea.Cmd { return open("oidc", oidcForm(pre)) }}}
	return d, nil
})

func oidcForm(pre oidcPrereqResult) openFunc {
	where := []string{"Authentik, proxkube creates it", "another service"}
	pick := where[0]
	if !pre.AuthentikInstalled {
		pick = where[1]
	}
	return form("Set up the login", "", "The address of the issuer must be reachable from the control planes with a valid certificate.", "Set up",
		[]field{{label: "Who checks the login", value: pick, options: where}, {label: "Issuer", value: pre.SuggestedIssuer, note: "https://…", need: true, check: func(s string) string {
			if !strings.HasPrefix(s, "https://") || notFlag(s) != "" {
				return "It starts with https://"
			}
			return ""
		}}, {label: "Client ID", value: pre.SuggestedClientID, need: true, check: notFlag}}, func(v []string) tea.Cmd {
			return open("job", func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
				return job(jobSpec{title: "Set up the login", ask: "All control planes get the new setting, one after the other.", fn: func(say func(string)) error {
					id, secret := v[2], ""
					if v[0] == where[0] {
						var err error
						if id, secret, err = createAuthentikOIDCProvider(cfg, say); err != nil {
							// going on would point Kubernetes at an application that does not exist
							return fmt.Errorf("authentik: %w (nothing was changed in Kubernetes)", err)
						}
						say("✓ Client ID: " + id)
						if secret != "" {
							say("  Client secret, shown only now: " + secret)
						}
					}
					return configureKubeAPIServerOIDC(cfg, v[1], id, secret, say)
				}})(cfg, path)
			})
		})
}

// ── Nautik ────────────────────────────────────────────────────────────────────

const pairingTTL = 15 * time.Minute

type nautikUIModel struct {
	screenBase
	cfg     runtimeConfig
	ok      bool // the warning was read
	loading bool
	link    nautikLink
	err     error
	until   time.Time
}

type nautikMsg struct {
	link nautikLink
	err  error
}

func openNautik(cfg runtimeConfig, _ string) (screen, tea.Cmd) {
	return newScreen(nautikUIModel{cfg: cfg}), nil
}

func (m nautikUIModel) stop() {
	if m.link.pairing != nil {
		m.link.pairing.Stop()
	}
}

func (m nautikUIModel) update(msg tea.Msg) (nautikUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case nautikMsg:
		m.loading, m.link, m.err, m.until = false, msg.link, msg.err, time.Now().Add(pairingTTL)
		if m.link.pairing != nil {
			return m, tea.Tick(pairingTTL, func(time.Time) tea.Msg { return nautikEndMsg{} })
		}
	case nautikEndMsg:
		m.stop()
		m.backToMenu = true
		return m, toast("The link for Nautik has expired")
	case tea.KeyPressMsg:
		switch k := msg.String(); {
		case isBack(k):
			m.backToMenu = true
		case k == "enter" && !m.ok:
			m.ok, m.loading = true, true
			cfg := m.cfg
			return m, func() tea.Msg { l, err := makeNautikLink(cfg); return nautikMsg{l, err} }
		case k == "c" && m.link.url != "":
			return m, copyText("Address", m.link.url)
		}
	}
	return m, nil
}

type nautikEndMsg struct{}

func (m nautikUIModel) page() ui.Page {
	p := ui.Page{Title: "Nautik", Sub: "Kubernetes app for iPhone and Mac, by another developer", Keys: []ui.Key{keyBack}}
	switch {
	case !m.ok:
		p.Dialog = ui.Danger(min(72, m.width), "Give Nautik full access?",
			"The link contains a key that may do everything in your cluster, and it does not expire. Whoever gets the link or the phone has full access. Nautik connects over Tailscale without checking the certificate of Kubernetes.\n\nFor looking and restarting apps, the iPhone app of proxkube is enough.\n\nTo take the access back later: kubectl delete serviceaccount -n "+nautik.SANamespace+" "+nautik.SAName,
			ui.Key{Key: "⏎", Does: "create the link"}, ui.Key{Key: "esc", Does: "cancel"})
	case m.loading:
		p.Body = ui.Loading(m.spinFrame, "Preparing the access, this can take two minutes …")
	case m.err != nil:
		p.Body = ui.Result(false, "That did not work", nautikHelp(m.err), m.width)
	default:
		p.Plain = true
		p.Right = ui.C(ui.Dim, clock(time.Until(m.until))+" left")
		p.Keys = []ui.Key{{Key: "c", Does: "copy the address"}, {Key: "esc", Does: "end the link"}}
		p.Body = strings.Join(qrWith(m.link.url, m.width, func(w int) []string {
			return steps(w, "Turn on Tailscale on the iPhone", "Scan the code with the camera and open it in Safari", "Tap on “Open in Nautik”")
		}), "\n")
	}
	return p
}

// ── proxkube itself ───────────────────────────────────────────────────────────

var openAbout = report("About proxkube", "", func(cfg runtimeConfig, path string) (reportData, error) {
	return reportData{sub: versionString(), keys: []rowAction{{key: "u", label: "update", do: func() tea.Cmd { return open("update", openSelfUpdate) }}}, draw: func(int) []string {
		return []string{ui.KV("Version", versionString(), "Runs on", runtime.GOOS+" "+runtime.GOARCH, "Configuration", path, "Access", cfg.KubeconfigPath, "Website", "https://proxkube.dev", "Code", "https://github.com/MarcelSchindel/proxkube")}
	}}, nil
})

func openSelfUpdate(cfg runtimeConfig, path string) (screen, tea.Cmd) {
	return job(jobSpec{title: "Update proxkube", args: []string{"update"}, done: "Start proxkube again to use the new version", ask: "The newest version is loaded from GitHub and its checksum is compared. Your clusters are not touched."})(cfg, path)
}

var openAudit = form("Report", "For yourself, or to ask somebody for help", "proxkube writes down versions, nodes, add-ons and the results of the checks. Nothing is changed. Look through it before you give it to somebody: it contains names and addresses of your network.", "Create",
	[]field{{label: "Folder", value: "proxkube-report", need: true, check: func(s string) string {
		if strings.HasPrefix(s, "-") {
			return "That does not look right"
		}
		return ""
	}}}, func(v []string) tea.Cmd {
		return openJob(jobSpec{title: "Report", args: []string{"audit", "--out", v[0]}})
	})
