package main

import (
	"errors"
	"fmt"

	"rsc.io/qr"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

// runMobile is `proxkube mobile [new-code]`: how to open the iPhone app.
func runMobile(cfg runtimeConfig, args []string) error {
	if pi.MobileAccessCode(cfg) == "" {
		return errors.New("the app is not installed – run: proxkube addon install mobile")
	}
	if rest := collectCommandArgs(args, "mobile"); len(rest) > 0 {
		if rest[0] != "new-code" {
			return errors.New("usage: proxkube mobile [new-code]")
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
