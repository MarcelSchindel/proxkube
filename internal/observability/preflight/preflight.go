// Package preflight validates API credentials required by selected addons
// before installation begins.
package preflight

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/observability/health"
)

// fastTimeout is for lightweight health checks and version lookups.
const fastTimeout = 8 * time.Second

// ─── types ────────────────────────────────────────────────────────────────────

// Status indicates the outcome of a preflight check.
type Status int

const (
	StatusOK      Status = iota // token valid and active
	StatusMissing               // env var not set — warn but non-fatal
	StatusInvalid               // API explicitly rejected the token
	StatusError                 // network / parse error during check
	StatusSkipped               // addon not selected — check not run
)

// Result is the outcome of a single preflight check.
type Result struct {
	Name   string   // human label, e.g. "Cloudflare API Token"
	Addons []string // which addons require this credential
	Status Status
	Detail string // one-line explanation
}

// Item is a minimal view of an addon selection that preflight needs.
type Item struct {
	Name      string
	Selected  bool
	Installed bool
}

// ─── entry point ──────────────────────────────────────────────────────────────

// RunChecks validates all API credentials required by the selected addons.
// Runs concurrently; returns when all checks finish or time out.
func RunChecks(cfg core.Config, items []Item) []Result {
	selected := map[string]bool{}
	for _, item := range items {
		if item.Selected && !item.Installed {
			selected[item.Name] = true
		}
	}

	client := &http.Client{Timeout: fastTimeout}

	var checks []func() Result

	// Cloudflare — required by external-dns and cert-manager (ACME DNS-01).
	if selected["external-dns"] || selected["cert-manager"] || selected["traefik"] {
		checks = append(checks, func() Result {
			return checkCloudflareToken(cfg, client)
		})
	}

	// TLS certificate backup from a previous cluster destroy.
	if selected["cert-manager"] {
		checks = append(checks, func() Result {
			return checkTLSBackup(cfg)
		})
	}

	// Tailscale OAuth credentials.
	if selected["tailscale"] {
		checks = append(checks, func() Result {
			return checkTailscaleOAuth(cfg, client)
		})
	}

	if len(checks) == 0 {
		return []Result{{
			Name:   "No external API credentials required",
			Addons: nil,
			Status: StatusOK,
			Detail: "all selected addons are self-hosted",
		}}
	}

	// Run all checks concurrently.
	out := make([]Result, len(checks))
	done := make(chan struct{}, len(checks))
	for i, fn := range checks {
		i, fn := i, fn
		go func() {
			out[i] = fn()
			done <- struct{}{}
		}()
	}
	for range checks {
		<-done
	}
	return out
}

// ─── individual checks ────────────────────────────────────────────────────────

func checkCloudflareToken(cfg core.Config, client *http.Client) Result {
	r := Result{
		Name:   "Cloudflare API Token",
		Addons: []string{"external-dns", "cert-manager"},
	}
	token := strings.TrimSpace(health.EnvString(cfg.RawEnv, "CLOUDFLARE_API_TOKEN"))
	if token == "" {
		r.Status = StatusMissing
		r.Detail = "CLOUDFLARE_API_TOKEN not set — DNS automation will be skipped"
		return r
	}

	req, err := http.NewRequest("GET", "https://api.cloudflare.com/client/v4/user/tokens/verify", nil)
	if err != nil {
		r.Status = StatusError
		r.Detail = "could not build request: " + err.Error()
		return r
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		r.Status = StatusError
		r.Detail = "network error: " + err.Error()
		return r
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var payload struct {
		Success bool `json:"success"`
		Result  struct {
			Status string `json:"status"`
		} `json:"result"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(body, &payload)

	if resp.StatusCode == 200 && payload.Success && payload.Result.Status == "active" {
		r.Status = StatusOK
		r.Detail = "token is active"
		return r
	}
	r.Status = StatusInvalid
	if len(payload.Errors) > 0 {
		r.Detail = payload.Errors[0].Message
	} else {
		r.Detail = fmt.Sprintf("HTTP %d — token may be expired or lack permissions", resp.StatusCode)
	}
	return r
}

func checkTLSBackup(cfg core.Config) Result {
	r := Result{
		Name:   "Wildcard TLS Backup",
		Addons: []string{"cert-manager"},
	}
	backupPath := filepath.Join(cfg.LogDir, cfg.ClusterName+"-wildcard-tls.yaml")
	data, err := os.ReadFile(backupPath)
	if err != nil {
		r.Status = StatusMissing
		r.Detail = "no backup found — cert-manager will request a new certificate via ACME"
		return r
	}
	hasCrt := strings.Contains(string(data), "TLS_CRT=")
	hasKey := strings.Contains(string(data), "TLS_KEY=")
	if !hasCrt || !hasKey {
		r.Status = StatusMissing
		r.Detail = fmt.Sprintf("backup at %s is incomplete, new ACME request will be made", backupPath)
		return r
	}
	r.Status = StatusOK
	r.Detail = fmt.Sprintf("backup found at %s — wildcard-tls will be restored, no ACME request", backupPath)
	return r
}

func checkTailscaleOAuth(cfg core.Config, client *http.Client) Result {
	r := Result{
		Name:   "Tailscale OAuth Credentials",
		Addons: []string{"tailscale"},
	}
	id := strings.TrimSpace(health.EnvString(cfg.RawEnv, "TAILSCALE_OAUTH_CLIENT_ID"))
	secret := strings.TrimSpace(health.EnvString(cfg.RawEnv, "TAILSCALE_OAUTH_CLIENT_SECRET"))

	if id == "" || secret == "" {
		r.Status = StatusMissing
		r.Detail = "TAILSCALE_OAUTH_CLIENT_ID / SECRET not set"
		return r
	}

	data := url.Values{
		"client_id":     {id},
		"client_secret": {secret},
		"grant_type":    {"client_credentials"},
	}
	resp, err := client.PostForm("https://api.tailscale.com/api/v2/oauth/token", data)
	if err != nil {
		r.Status = StatusError
		r.Detail = "network error: " + err.Error()
		return r
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode == 200 {
		r.Status = StatusOK
		r.Detail = "OAuth credentials valid"
		return r
	}
	r.Status = StatusInvalid
	msg := strings.TrimSpace(string(body))
	if len(msg) > 80 {
		msg = msg[:80] + "…"
	}
	r.Detail = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, msg)
	return r
}
