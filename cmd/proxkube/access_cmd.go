package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"time"

	"rsc.io/qr"
)

// access_cmd.go – node, oidc and nautik: what the pages of the same name do,
// for scripts and for proxkube Desktop.

// ── node ──────────────────────────────────────────────────────────────────────

var nodeID = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)

func nodeCommand(action, name string) ([]string, error) {
	if !nodeID.MatchString(name) {
		return nil, errors.New("usage: proxkube node <cordon | uncordon | drain> <name>")
	}
	switch action {
	case "cordon", "uncordon":
		return []string{action, name}, nil
	case "drain":
		return []string{"drain", name, "--ignore-daemonsets", "--delete-emptydir-data", "--timeout=10m"}, nil
	}
	return nil, fmt.Errorf("unknown node subcommand %q — use: cordon, uncordon, drain", action)
}

func runNodeCLI(cfg runtimeConfig, _ string, args []string) error {
	rest := append(collectCommandArgs(args, "node"), "", "")
	cmd, err := nodeCommand(rest[0], rest[1])
	if err != nil {
		return err
	}
	out, err := kubectlRun(cfg, cmd...)
	fmt.Println(strings.TrimSpace(out))
	return err
}

// ── oidc ──────────────────────────────────────────────────────────────────────

// setupOIDC lets Kubernetes trust a login service. Without a client ID
// proxkube creates the application in Authentik.
func setupOIDC(cfg runtimeConfig, issuer, clientID string, say func(string)) error {
	if !strings.HasPrefix(issuer, "https://") || notFlag(issuer) != "" {
		return errors.New("the address of the issuer starts with https://")
	}
	secret := ""
	if clientID == "" {
		var err error
		if clientID, secret, err = createAuthentikOIDCProvider(cfg, say); err != nil {
			// going on would point Kubernetes at an application that does not exist
			return fmt.Errorf("authentik: %w (nothing was changed in Kubernetes)", err)
		}
		say("✓ Client ID: " + clientID)
		if secret != "" {
			say("  Client secret, shown only now: " + secret)
		}
	}
	return configureKubeAPIServerOIDC(cfg, issuer, clientID, secret, say)
}

func runOIDCCLI(cfg runtimeConfig, _ string, args []string) error {
	rest := append(collectCommandArgs(args, "oidc"), "")
	switch rest[0] {
	case "status":
		pre, err := checkOIDCPrereqs(cfg)
		if err != nil {
			return err
		}
		if hasFlag(rest, "--json") {
			return printJSON(map[string]any{"authentik": pre.AuthentikInstalled, "issuer": pre.SuggestedIssuer, "clientId": pre.SuggestedClientID})
		}
		fmt.Printf("Authentik installed: %t\nIssuer:              %s\n", pre.AuthentikInstalled, pre.SuggestedIssuer)
		return nil
	case "setup":
		return setupOIDC(cfg, flagString(rest, "--issuer"), flagString(rest, "--client-id"), func(l string) { fmt.Println(l) })
	}
	return errors.New("usage: proxkube oidc <status [--json] | setup --issuer https://… [--client-id <id>]>   (without --client-id the application is created in Authentik)")
}

// ── nautik ────────────────────────────────────────────────────────────────────

// runNautikCLI offers the link until it expires, the program is stopped or,
// for proxkube Desktop, its input is closed.
func runNautikCLI(cfg runtimeConfig, _ string, args []string) error {
	asJSON := hasFlag(args, "--json")
	if !asJSON {
		fmt.Println("Nautik gets full access to the cluster, and the access does not expire. Preparing the link …")
	}
	link, err := makeNautikLink(cfg)
	if err != nil {
		return errors.New(nautikHelp(err))
	}
	defer link.pairing.Stop()
	end := make(chan os.Signal, 1)
	signal.Notify(end, os.Interrupt)
	closed := make(chan struct{})
	if asJSON {
		rows, err := qrRows(link.url)
		if err != nil {
			return err
		}
		// one line: the app reads it while we go on
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"url": link.url, "qr": rows, "minutes": int(pairingTTL.Minutes())}); err != nil {
			return err
		}
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); close(closed) }()
	} else {
		if code, err := qr.Encode(link.url, qr.M); err == nil {
			for _, l := range renderQRHalfBlocks(code) {
				fmt.Println("  " + l)
			}
		}
		fmt.Printf("\n  %s\n\n  Scan it with the iPhone (Tailscale on). It works for %d minutes, ctrl+c ends it.\n", link.url, int(pairingTTL.Minutes()))
	}
	select {
	case <-end:
	case <-closed:
	case <-time.After(pairingTTL):
	}
	return nil
}
