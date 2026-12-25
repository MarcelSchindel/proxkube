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

// runMobile is `proxkube mobile [new-code]`: how to open the iPhone app.
func runMobile(cfg runtimeConfig, args []string) error {
	if pi.MobileAccessCode(cfg) == "" {
		return errors.New("the app is not installed – run: proxkube addon install mobile")
	}
	asJSON := hasFlag(args, "--json")
	if rest := collectCommandArgs(args, "mobile"); len(rest) > 0 && rest[0] != "--json" {
		if rest[0] != "new-code" {
			return errors.New("usage: proxkube mobile [new-code | --json]")
		}
		fmt.Println("Creating a new access code – all devices are logged out …")
		if err := pi.MobileNewCode(cfg); err != nil {
			return fmt.Errorf("mobile: %w", err)
		}
	}
	url := pi.MobileURL(cfg)
	if url == "" {
		return errors.New("the app has no address yet – enable MagicDNS and HTTPS certificates at https://login.tailscale.com/admin/dns and try again in a minute")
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
