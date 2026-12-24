package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/kubectl"
)

// velero_check.go — `proxkube velero-check --namespace <ns> [--backup <name>]`:
// restores one namespace from the newest completed Velero backup into
// "<ns>-restoretest", waits until its pods run, reports and deletes the copy.
// Proves the backup actually restores, without touching the original.

type veleroBackup struct {
	Name      string
	Completed time.Time
	Phase     string
}

func latestCompletedBackup(raw string) (string, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Status struct {
				Phase          string `json:"phase"`
				CompletionTime string `json:"completionTimestamp"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return "", fmt.Errorf("parse backups: %w", err)
	}
	var done []veleroBackup
	for _, it := range list.Items {
		if it.Status.Phase != "Completed" {
			continue
		}
		t, _ := time.Parse(time.RFC3339, it.Status.CompletionTime)
		done = append(done, veleroBackup{Name: it.Metadata.Name, Completed: t, Phase: it.Status.Phase})
	}
	if len(done) == 0 {
		return "", fmt.Errorf("no completed Velero backup found")
	}
	sort.Slice(done, func(i, j int) bool { return done[i].Completed.After(done[j].Completed) })
	return done[0].Name, nil
}

func flagString(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func runVeleroCheck(cfg runtimeConfig, args []string) error {
	ns := flagString(args, "--namespace")
	if ns == "" {
		return fmt.Errorf("usage: proxkube velero-check --namespace <ns> [--backup <name>]")
	}
	backup := flagString(args, "--backup")
	if backup == "" {
		raw, err := kubectl.Run(cfg, "get", "backups.velero.io", "-n", "velero", "-o", "json")
		if err != nil {
			return fmt.Errorf("list Velero backups (is Velero installed?): %w %s", err, strings.TrimSpace(raw))
		}
		if backup, err = latestCompletedBackup(raw); err != nil {
			return err
		}
	}
	target := ns + "-restoretest"
	name := fmt.Sprintf("proxkube-restoretest-%d", time.Now().Unix())
	fmt.Printf("→ Restoring %s from backup %s into %s…\n", ns, backup, target)
	manifest := fmt.Sprintf(`apiVersion: velero.io/v1
kind: Restore
metadata:
  name: %s
  namespace: velero
spec:
  backupName: %s
  includedNamespaces: [%q]
  namespaceMapping:
    %q: %q
  restorePVs: true
`, name, backup, ns, ns, target)
	if err := kubectl.Apply(cfg, manifest); err != nil {
		return fmt.Errorf("create restore: %w", err)
	}
	defer func() {
		fmt.Printf("→ Cleaning up %s…\n", target)
		_, _ = kubectl.Run(cfg, "delete", "namespace", target, "--wait=false")
		_, _ = kubectl.Run(cfg, "delete", "restores.velero.io", name, "-n", "velero", "--wait=false")
	}()

	phase := ""
	for i := 0; i < 120 && phase != "Completed" && phase != "PartiallyFailed" && phase != "Failed"; i++ {
		time.Sleep(5 * time.Second)
		out, _ := kubectl.Run(cfg, "get", "restores.velero.io", name, "-n", "velero", "-o", "jsonpath={.status.phase}")
		phase = strings.TrimSpace(out)
	}
	fmt.Println("  restore phase:", phase)
	if phase != "Completed" {
		return fmt.Errorf("restore did not complete (phase %q) — the backup is not fully restorable", phase)
	}
	fmt.Println("→ Waiting for the restored pods (up to 5 min)…")
	out, err := kubectl.RunTimeout(cfg, 6*time.Minute, "wait", "--for=condition=Ready", "pods", "--all", "-n", target, "--timeout=300s")
	fmt.Println("  " + strings.ReplaceAll(strings.TrimSpace(out), "\n", "\n  "))
	if err != nil {
		return fmt.Errorf("restored pods did not become Ready: %w", err)
	}
	fmt.Printf("✓ Backup %s restores %s successfully.\n", backup, ns)
	return nil
}
