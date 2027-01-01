package main

import (
	"fmt"

	"github.com/MarcelSchindel/proxkube/internal/observability/preflight"
)

// checkAddonKeys tries the keys an add-on needs at Cloudflare or Tailscale and
// says what it finds. It does not stop the installation: Cloudflare refuses this
// question for keys of an account (not of a user), although they work.
func checkAddonKeys(cfg runtimeConfig, name string) {
	switch name {
	case "cert-manager", "external-dns", "tailscale":
	default:
		return
	}
	for _, r := range preflight.RunChecks(cfg, []preflight.Item{{Name: name, Selected: true}}) {
		mark := "⚠"
		if r.Status == preflight.StatusOK {
			mark = "✓"
		}
		fmt.Printf("  %s %s: %s\n", mark, r.Name, r.Detail)
	}
}
