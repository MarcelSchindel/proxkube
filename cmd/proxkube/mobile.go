package main

import (
	"errors"
	"fmt"

	"rsc.io/qr"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

// qrRows draws the text as a QR code: one string per row, '1' is a dark module.
func qrRows(text string) ([]string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	rows := make([]string, code.Size)
	for y := range rows {
		row := make([]byte, code.Size)
		for x := range row {
			row[x] = '0'
			if code.Black(x, y) {
				row[x] = '1'
			}
		}
		rows[y] = string(row)
	}
	return rows, nil
}

// printMobileJSON is the output for the Desktop. The QR code contains only the
// address, never the access code.
func printMobileJSON(url, accessCode string, tailnet bool) error {
	rows, err := qrRows(url)
	if err != nil {
		return err
	}
	return printJSON(map[string]any{"url": url, "code": accessCode, "tailnet": tailnet, "qr": rows})
}

var errMobileNoAddress = errors.New("the app has no address yet – enable MagicDNS and HTTPS certificates at https://login.tailscale.com/admin/dns and try again in a minute")

// runMobile is `proxkube mobile [new-code]`: how to open the iPhone app.
func runMobile(cfg runtimeConfig, args []string) error {
	if pi.MobileAccessCode(cfg) == "" {
		return errors.New("the app is not installed – run: proxkube addon install mobile")
	}
	asJSON := hasFlag(args, "--json")
	if rest := collectCommandArgs(args, "mobile"); len(rest) > 0 && rest[0] != "--json" {
		if rest[0] == "api" {
			return runMobileAPI(cfg, firstPositional(rest), asJSON)
		}
		if rest[0] != "new-code" {
			return errors.New("usage: proxkube mobile [new-code | api [on | off | new-key]] [--json]")
		}
		fmt.Println("Creating a new access code – all devices are logged out …")
		if err := pi.MobileNewCode(cfg); err != nil {
			return fmt.Errorf("mobile: %w", err)
		}
	}
	url := pi.MobileURL(cfg)
	if url == "" {
		return errMobileNoAddress
	}
	if asJSON {
		return printMobileJSON(url, pi.MobileAccessCode(cfg), !pi.MobileUsesDomain(cfg))
	}
	if code, err := qr.Encode(url, qr.M); err == nil {
		for _, line := range renderQRHalfBlocks(code) {
			fmt.Println("  " + line)
		}
	}
	fmt.Printf("\n  Address      %s\n  Access code  %s\n\n", url, pi.MobileAccessCode(cfg))
	if !pi.MobileUsesDomain(cfg) {
		fmt.Println("  1. Turn on Tailscale on the iPhone")
	} else {
		fmt.Println("  1. Log in with Authentik when asked")
	}
	fmt.Println("  2. Open the address in Safari › Share › Add to Home Screen")
	fmt.Println("  3. Open proxkube from the home screen and enter the access code")
	return nil
}

// runMobileAPI is `proxkube mobile api`: the state of the cluster for other
// programs, with a key that can only read.
func runMobileAPI(cfg runtimeConfig, sub string, asJSON bool) error {
	if pi.MobileURL(cfg) == "" {
		return errMobileNoAddress
	}
	key := ""
	switch sub {
	case "":
	case "on", "new-key", "off":
		if sub == "on" && pi.MobileAPIAddress(cfg) != "" {
			return errors.New("it is on already – a new key instead of the old one: proxkube mobile api new-key")
		}
		var err error
		if key, err = pi.MobileAPI(buildPostInstallDeps(), cfg, versionString(), sub != "off"); err != nil {
			return fmt.Errorf("status API: %w", err)
		}
	default:
		return errors.New("usage: proxkube mobile api [on | off | new-key] [--json]")
	}
	url := pi.MobileAPIAddress(cfg)
	if asJSON {
		return printJSON(map[string]any{"on": url != "", "url": url, "key": key})
	}
	if url == "" {
		fmt.Println("The status API is off. Switch it on: proxkube mobile api on")
		return nil
	}
	fmt.Println("The status API is on.")
	fmt.Println("\n  Address  " + url)
	if key != "" {
		fmt.Println("  Key      " + key)
		fmt.Println("\nThe key is shown only now. Keep it where the other program keeps its passwords.")
		fmt.Printf("Try it:  curl -H 'Authorization: Bearer %s' %s\n", key, url)
	}
	return nil
}
