package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// exportClusterSnapshot creates a fresh etcd snapshot on the control-plane,
// then downloads it to localPath (on the proxkube host) via base64 over SSH.
func exportClusterSnapshot(cfg runtimeConfig, localPath string, onLine func(string)) error {
	cp1 := incrementIPv4(cfg.CPIPStart, 0)
	dir := cfg.ETCDBackupDir
	if dir == "" {
		dir = "/var/lib/etcd-backups"
	}
	snapName := fmt.Sprintf("migrate-%s.db", time.Now().UTC().Format("20060102-150405"))
	snapPath := path.Join(dir, snapName) // on the node: never with the separator of this computer

	onLine("→ Creating etcd snapshot on control-plane…")
	if err := createEtcdSnapshot(cfg, onLine); err != nil {
		return fmt.Errorf("create snapshot: %w", err)
	}

	// Find the newest .db file in the backup dir (the one we just created)
	listOut, err := vmSSH(cfg, cp1,
		fmt.Sprintf("sudo ls -1t %s/*.db 2>/dev/null | head -1", dir))
	if err != nil || strings.TrimSpace(listOut) == "" {
		// Fall back to the expected name
		listOut = snapPath
	}
	remotePath := strings.TrimSpace(listOut)

	onLine(fmt.Sprintf("→ Downloading %s → %s…", path.Base(remotePath), localPath))
	b64out, err := vmSSH(cfg, cp1,
		fmt.Sprintf("sudo base64 -w 0 %s", shellEscape(remotePath)))
	if err != nil {
		return fmt.Errorf("base64 read snapshot: %w", err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64out))
	if err != nil {
		return fmt.Errorf("decode snapshot: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(localPath), 0700); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	if err := os.WriteFile(localPath, data, 0600); err != nil {
		return fmt.Errorf("write %s: %w", localPath, err)
	}

	onLine(fmt.Sprintf("✓ Snapshot exported to %s (%d bytes)", localPath, len(data)))
	onLine("")
	onLine("Next steps:")
	onLine("  1. Install the target cluster (same K8s version) with proxkube")
	onLine("  2. Switch your .env to the target cluster config")
	onLine("  3. Use 'Cluster Migrate → Restore from File' to restore this snapshot")
	return nil
}

// importClusterSnapshot uploads a local .db file to the target cluster's
// control-plane and runs restoreEtcdSnapshot on it.
func importClusterSnapshot(cfg runtimeConfig, localPath string, onLine func(string)) error {
	cp1 := incrementIPv4(cfg.CPIPStart, 0)
	dir := cfg.ETCDBackupDir
	if dir == "" {
		dir = "/var/lib/etcd-backups"
	}

	stat, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("open %s: %w", localPath, err)
	}
	if stat.Size() == 0 {
		return fmt.Errorf("file %s is empty", localPath)
	}

	onLine(fmt.Sprintf("→ Reading %s (%d bytes)…", localPath, stat.Size()))
	data, err := os.ReadFile(localPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", localPath, err)
	}

	snapName := filepath.Base(localPath)
	if !strings.HasSuffix(snapName, ".db") {
		snapName += ".db"
	}
	remotePath := path.Join(dir, snapName)

	onLine(fmt.Sprintf("→ Uploading to %s on %s…", remotePath, cp1))
	b64data := base64.StdEncoding.EncodeToString(data)
	uploadCmd := fmt.Sprintf(
		"sudo mkdir -p %s && echo %s | base64 -d | sudo tee %s >/dev/null && sudo chmod 600 %s",
		shellEscape(dir),
		shellEscape(b64data),
		shellEscape(remotePath),
		shellEscape(remotePath),
	)
	if _, err := vmSSH(cfg, cp1, uploadCmd); err != nil {
		return fmt.Errorf("upload snapshot: %w", err)
	}
	onLine(fmt.Sprintf("  ✓ Uploaded %s", snapName))

	onLine("→ Restoring etcd from snapshot…")
	return restoreEtcdSnapshot(cfg, snapName, onLine)
}
