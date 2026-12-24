package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func runCheckUpdates(cfg runtimeConfig, cfgPath string) error {
	cp1IP := incrementIPv4(cfg.CPIPStart, 0)
	fmt.Println("Checking for Kubernetes updates")

	currentRaw := strings.TrimSpace(clusterServerVersion(cfg, cp1IP))
	current, curOK := normalizeVersion(currentRaw)

	latest, err := latestStableKubernetesVersion()
	if err != nil {
		if curOK {
			fmt.Printf("  Current cluster version: v%s\n", current)
		} else {
			fmt.Printf("  Current cluster version: %s\n", firstNonEmpty(currentRaw, "unknown"))
		}
		fmt.Println("  Could not fetch latest version - check internet connectivity.")
		return nil
	}
	latest, latOK := normalizeVersion(latest)
	if !latOK {
		fmt.Printf("  Current cluster version: %s\n", displayVersion(current, curOK, currentRaw))
		fmt.Printf("  Latest stable version:   %s\n", firstNonEmpty(latest, "unknown"))
		fmt.Println("  Could not parse latest stable version.")
		return nil
	}

	fmt.Printf("  Current cluster version: %s\n", displayVersion(current, curOK, currentRaw))
	fmt.Printf("  Latest stable version:   v%s\n", latest)

	curV, ok := parseSemver(current)
	if !ok {
		fmt.Println("  Could not determine current cluster semver; skipping compare.")
		return nil
	}
	latV, _ := parseSemver(latest)

	if curV.Major == latV.Major && curV.Minor == latV.Minor {
		if curV.Patch < latV.Patch {
			fmt.Printf("  Patch update available: v%s -> v%s\n", current, latest)
			notifyUpdate(cfg, "Kubernetes patch update available",
				fmt.Sprintf("Cluster %s: v%s -> v%s\nUpgrade: ./proxkube.sh --config %s upgrade %s",
					cfg.ClusterName, current, latest, defaultConfigArg(cfgPath), latV.MajorMinor()), 16776960)
		} else {
			fmt.Printf("  Cluster is up to date (v%s).\n", current)
		}
		return nil
	}

	if curV.Major == latV.Major {
		fmt.Printf("  Minor version update available: v%s -> v%s\n", current, latest)
	} else {
		fmt.Printf("  Major version update available: v%s -> v%s\n", current, latest)
	}
	notifyUpdate(cfg, "Kubernetes update available",
		fmt.Sprintf("Cluster %s: v%s -> v%s\nUpgrade: ./proxkube.sh --config %s upgrade %s",
			cfg.ClusterName, current, latest, defaultConfigArg(cfgPath), latV.MajorMinor()), 3447003)
	return nil
}

func runSetupUpdateCron(cfg runtimeConfig, cfgPath string) error {
	fmt.Println("Setting up K8s update check cron job")
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	exe = filepath.Clean(exe)
	configArg := strings.TrimSpace(cfgPath)
	if configArg == "" {
		configArg = "k8s.env"
	}
	cronCmd := fmt.Sprintf("0 9 * * 1 root %s --config %s check-updates >> /var/log/proxkube-updates.log 2>&1", exe, configArg)
	cronPath := "/etc/cron.d/proxkube-updates"
	content := cronCmd + "\n"
	if err := os.WriteFile(cronPath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write %s: %w (run as root)", cronPath, err)
	}
	fmt.Println("  Update check cron job created: every Monday at 09:00.")
	fmt.Printf("  Cron file: %s\n", cronPath)
	fmt.Println("  Log:       /var/log/proxkube-updates.log")
	fmt.Printf("  Manual run: %s --config %s check-updates\n", exe, configArg)
	notifyUpdate(cfg, "Kubernetes update cron configured",
		fmt.Sprintf("Cluster %s: weekly update check configured on host.", cfg.ClusterName), 3066993)
	return nil
}

func latestStableKubernetesVersion() (string, error) {
	client := http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get("https://dl.k8s.io/release/stable.txt")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("unexpected status: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(body)), nil
}

func parseSemver(v string) (semver, bool) {
	p := strings.Split(strings.TrimSpace(strings.TrimPrefix(v, "v")), ".")
	if len(p) < 3 {
		return semver{}, false
	}
	major, err := strconv.Atoi(strings.TrimSpace(p[0]))
	if err != nil {
		return semver{}, false
	}
	minor, err := strconv.Atoi(strings.TrimSpace(p[1]))
	if err != nil {
		return semver{}, false
	}
	patchDigits := takeLeadingDigits(strings.TrimSpace(p[2]))
	patch, err := strconv.Atoi(patchDigits)
	if err != nil {
		return semver{}, false
	}
	return semver{Major: major, Minor: minor, Patch: patch}, true
}

func defaultConfigArg(cfgPath string) string {
	if strings.TrimSpace(cfgPath) == "" {
		return "k8s.env"
	}
	return cfgPath
}

func notifyUpdate(cfg runtimeConfig, title, body string, color int) {
	if url := strings.TrimSpace(cfg.EnvString("ALERTMANAGER_DISCORD_WEBHOOK")); url != "" {
		payload := map[string]any{
			"embeds": []map[string]any{
				{
					"title":       title,
					"description": body,
					"color":       color,
				},
			},
		}
		_ = postJSON(url, payload)
	}
	if url := strings.TrimSpace(cfg.EnvString("ALERTMANAGER_SLACK_WEBHOOK")); url != "" {
		payload := map[string]string{"text": fmt.Sprintf("*%s*\n%s", title, body)}
		_ = postJSON(url, payload)
	}
}

type semver struct {
	Major int
	Minor int
	Patch int
}

func (s semver) MajorMinor() string {
	return fmt.Sprintf("%d.%d", s.Major, s.Minor)
}

func normalizeVersion(v string) (string, bool) {
	s := strings.TrimSpace(strings.TrimPrefix(v, "v"))
	if s == "" {
		return "", false
	}
	parts := strings.Split(s, ".")
	if len(parts) < 3 {
		return s, false
	}
	patch := takeLeadingDigits(parts[2])
	if patch == "" {
		return s, false
	}
	return fmt.Sprintf("%s.%s.%s", strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), patch), true
}

func takeLeadingDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func displayVersion(normalized string, ok bool, raw string) string {
	if ok {
		return "v" + normalized
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "unknown"
	}
	if strings.HasPrefix(raw, "v") {
		return raw
	}
	return raw
}

func postJSON(url string, payload any) error {
	buf, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: httpClientFastTimeout}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(buf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("webhook returned %s", resp.Status)
	}
	return nil
}
