package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Both programs can do the same. Every page of the terminal names what the
// Windows app has for it, as a text from its code. What only makes sense on one
// side is listed with the reason.
var inWindowsApp = map[string]string{
	"install": `"Cluster installieren"`, "doctor": "doctor --json", "setup": "class SetupPage", "production": "production plan --json", "ha-plan": "ha discover --json", "nodes": "node drain", "upgrade": "upgrade --plan --json",
	"os-upgrade": "os-upgrade --yes", "certs": "cert-rotate --yes", "maintenance": "class Maintenance", "diagram": "ExportPng", "status": `"System-Pods (kube-system)"`, "load": `"Speicherplatz"`,
	"clusters": `"Alle Cluster"`, "hetzner": `"Deine Server"`, "hetzner-setup": "class HetznerSetupPage", "hetzner-offers": `"Angebote suchen"`, "hetzner-orders": `"Bestellungen"`,
	"reinstall": "install --reinstall", "destroy": `"destroy"`, "apps": "app install", "bundles": "class BundlePicker", "own": `"Eigener Container"`, "addons": "addon install", "fits": `"Was passt noch hinein?"`,
	"needs": `"Wird gebraucht von"`, "secrets": "secrets --json", "ingress": "ingress", "volumes": "persistentvolumeclaims|pvc", "gitops": "gitops auto {name} off", "gitops-setup": "gitops setup", "gitops-rules": "GITOPS_ENFORCE",
	"health": "health --json", "problems": "class Advisor", "pods": `"Logs vor dem Absturz"`, "security": "security --json", "scan": "class Trivy", "updates": "addon-outdated", "ha": "ha status --json", "ha-test": "ha test --node",
	"kuma": "uptime-kuma-sync", "app-backup": "app-backup setup", "app-restore": "app-backup restore", "etcd": "etcd-snap import", "vm-snaps": "vm-snap rollback", "schedule": "backup-schedule status", "velero": "velero-check", "vault": "vault unseal",
	"logs": "class LogsPage", "events": `"Letzte Ereignisse"`, "history": "HistoryDir", "install-log": `"Letzte Installation ansehen"`, "config": "class ConfigPage", "versions": "class ConfigHistory",
	"cloudflare": "CheckCloudflare", "oidc": "oidc setup", "language": "class Lang", "mobile": "class MobileQr", "claude": "class McpBridge", "nautik": "nautik --json", "transfer": "class Transfer", "self-update": "class GitHubUpdate",
	"audit": "class DiagReport", "about": `"proxkube Desktop"`,
}

func TestBothProgramsCanDoTheSame(t *testing.T) {
	var code strings.Builder
	err := filepath.WalkDir("../../desktop/ProxkubeDesktop", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(p, ".cs") || filepath.Base(p) == "ConfigLabelsDe.cs" {
			return err
		}
		b, err := os.ReadFile(p)
		code.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]bool{}
	for _, e := range catalog() {
		pages[e.action] = true
		want, ok := inWindowsApp[e.action]
		if !ok {
			t.Errorf("does the Windows app have “%s” (%s) too? Then add it here", e.title, e.action)
			continue
		}
		found := false
		for _, w := range strings.Split(want, "|") {
			found = found || strings.Contains(code.String(), w)
		}
		if !found {
			t.Errorf("“%s” is missing in the Windows app (%s)", e.title, want)
		}
	}
	for action := range inWindowsApp {
		if !pages[action] {
			t.Errorf("the terminal has no page %s any more", action)
		}
	}
}
