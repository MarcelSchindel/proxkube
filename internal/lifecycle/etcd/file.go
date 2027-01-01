package etcd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/MarcelSchindel/proxkube/internal/core"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// file.go – takes snapshots off the cluster and brings them back. The ones on
// the control planes are gone together with them.

// replaced by tests
var (
	download   = sshpkg.Download
	uploadFile = sshpkg.Upload
)

// Download copies a snapshot to this computer and checks that it arrived
// completely. An empty name picks the newest. It contains all Secrets.
func Download(cfg core.Config, name, to string, onLine func(string)) error {
	entry, dir, err := find(cfg, name)
	if err != nil {
		return err
	}
	if info, err := os.Stat(to); to == "" || err == nil && info.IsDir() {
		to = filepath.Join(to, cfg.ClusterName+"-"+entry.Name)
	}
	if _, err := os.Stat(to); err == nil {
		return fmt.Errorf("%s already exists", to)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	onLine(fmt.Sprintf("→ Copying %s from %s…", entry.Name, entry.On[0]))
	part := to + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	err = errors.Join(download(cfg, entry.On[0], "sudo cat "+shellEscape(remotePath(dir, entry.Name)), f), f.Close())
	if info, serr := os.Stat(part); err == nil && (serr != nil || info.Size() != entry.Size) {
		err = errors.New("the copy is not complete")
	}
	if err == nil {
		err = os.Rename(part, to)
	}
	if err != nil {
		_ = os.Remove(part)
		return err
	}
	onLine("✓ " + to)
	onLine("  Keep it safe: it contains all passwords of the cluster.")
	return nil
}

// Import puts a snapshot file back onto all control planes and checks it. It
// must come from this cluster: another one has other keys.
func Import(cfg core.Config, file string, onLine func(string)) (string, error) {
	info, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	name := filepath.Base(file)
	if !validName.MatchString(name) || info.Size() == 0 {
		return "", fmt.Errorf("%s is not a snapshot (*.db)", file)
	}
	if _, _, err := find(cfg, name); err == nil {
		return "", fmt.Errorf("the cluster already has a snapshot %s", name)
	}
	dir := backupDir(cfg)
	for _, ip := range ControlPlanes(cfg) {
		onLine(fmt.Sprintf("→ Copying %s to %s…", name, ip))
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		to := shellEscape(remotePath(dir, name))
		err = uploadFile(cfg, ip, fmt.Sprintf("sudo mkdir -p %s && sudo tee %s >/dev/null && sudo chmod 600 %s", shellEscape(dir), to, to), f)
		_ = f.Close()
		if err != nil {
			return "", err
		}
	}
	return name, VerifySnapshot(cfg, name, onLine)
}
