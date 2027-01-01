package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// cloudflare.go – checks the token for Cloudflare and lets the user choose one
// of the domains it can see.

// cloudflareToken opens the right page with the needed rights filled in.
const cloudflareToken = "https://dash.cloudflare.com/profile/api-tokens?name=proxkube&permissionGroupKeys=%5B%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%5D"

// cloudflareZones returns the domains a token can see.
func cloudflareZones(ctx context.Context, token string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.cloudflare.com/client/v4/zones?per_page=50", http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cloudflare does not answer: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Success bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result []struct {
			Name string `json:"name"`
		} `json:"result"`
	}
	err = json.NewDecoder(resp.Body).Decode(&body)
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden, resp.StatusCode == http.StatusBadRequest:
		return nil, errors.New("cloudflare does not accept this token")
	case err != nil || !body.Success:
		if len(body.Errors) > 0 {
			return nil, errors.New("cloudflare: " + body.Errors[0].Message)
		}
		return nil, fmt.Errorf("cloudflare answered with %s", resp.Status)
	case len(body.Result) == 0:
		return nil, errors.New("the token is valid, but it sees no domain. Choose yours under “Zone Resources” when you create it")
	}
	zones := make([]string, len(body.Result))
	for i, z := range body.Result {
		zones[i] = z.Name
	}
	slices.Sort(zones)
	return zones, nil
}

var openCloudflare = report("Domain at Cloudflare", "", func(cfg runtimeConfig, _ string) (reportData, error) {
	now := "none yet"
	if d := cfg.EnvString("CLOUDFLARE_DOMAIN"); d != "" {
		now = d
	}
	return reportData{sub: "Real addresses and certificates for your apps", right: ui.C(ui.Dim, "now: ") + ui.B(ui.White, now),
		keys: []rowAction{{key: "c", label: "copy the link", do: func() tea.Cmd { return copyText("Link", cloudflareToken) }},
			{key: "t", label: "enter the token", do: func() tea.Cmd { return open("token", tokenForm(cfg)) }}},
		draw: func(w int) []string {
			return steps(w, "Copy the link and open it in a browser. The rights the token needs are filled in there", "Choose your domain under “Zone Resources” and create the token", "Enter the token here. proxkube checks it and shows your domains")
		}}, nil
})

func tokenForm(cfg runtimeConfig) openFunc {
	return form("Domain at Cloudflare", "", "The token is stored in the configuration on this computer.", "Check",
		[]field{{label: "API token", value: cfg.EnvString("CLOUDFLARE_API_TOKEN"), need: true, hide: true, check: notFlag}}, func(v []string) tea.Cmd {
			return func() tea.Msg {
				zones, err := cloudflareZones(context.Background(), v[0])
				if err != nil {
					return toastMsg{text: err.Error(), bad: true}
				}
				return openMsg{id: "zones", make: zoneForm(v[0], zones, cfg.EnvString("CLOUDFLARE_ZONE"), cfg.EnvString("CLOUDFLARE_DOMAIN"))}
			}
		})
}

func zoneForm(token string, zones []string, zone, domain string) openFunc {
	if !slices.Contains(zones, zone) {
		zone = zones[0]
	}
	return form("Domain at Cloudflare", "", "The token is valid. With the domain k8s.example.net an app gets an address such as jellyfin.k8s.example.net. For certificates and DNS, turn on the add-ons cert-manager and ExternalDNS.", "Save",
		[]field{{label: "Domain", value: zone, options: zones}, {label: "For the apps", note: "empty: k8s. and the domain", value: domain, check: notFlag}}, func(v []string) tea.Cmd {
			apps := firstNonEmpty(v[1], "k8s."+v[0])
			if apps != v[0] && !strings.HasSuffix(apps, "."+v[0]) {
				return func() tea.Msg { return toastMsg{text: apps + " does not belong to " + v[0], bad: true} }
			}
			return open("job", func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
				return job(jobSpec{title: "Save the domain", reload: true, done: "Next: Apps → Add-ons", fn: func(say func(string)) error {
					if err := core.SetConfigValues(path, map[string]string{"CLOUDFLARE_API_TOKEN": token, "CLOUDFLARE_ZONE": v[0], "CLOUDFLARE_DOMAIN": apps}); err != nil {
						return err
					}
					say("✓ The apps get addresses under " + apps)
					return nil
				}})(cfg, path)
			})
		})
}
