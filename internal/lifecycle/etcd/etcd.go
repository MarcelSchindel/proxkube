// Package etcd manages etcd snapshot creation, listing, deletion, and restore
// for kubeadm-managed Kubernetes clusters.
package etcd

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// SaveScript saves the etcd of the control plane it runs on. The schedule
// (internal/addon/backup) uses it too.
var SaveScript = core.UnixLines(saveScript)

//go:embed scripts/save.sh
var saveScript string

// SaveScriptPath is where SaveScript lies on the control planes.
const SaveScriptPath = "/usr/local/bin/proxkube-backup-etcd.sh"

// vm runs a command on a control plane; tests replace it.
var vm = sshpkg.VM

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.db$`)

// SnapshotEntry describes an etcd snapshot and where its copies are.
type SnapshotEntry struct {
	Name    string
	Size    int64
	ModTime time.Time
	On      []string // addresses of the control planes that have a copy
}

// SnapshotData holds the backup directory path and an ordered list of snapshots.
type SnapshotData struct {
	BackupDir string
	Snapshots []SnapshotEntry
}

// remotePath joins a path on the Linux node. filepath.Join would use the
// separator of this computer, a backslash on Windows.
func remotePath(dir, name string) string { return path.Join(dir, name) }

// strayPrefix starts the names of snapshots that proxkube on Windows used to
// put into the home directory instead of the backup directory: the shell had
// swallowed the backslashes of "\\var\\lib\\etcd-backups\\".
const strayPrefix = "varlibetcd-backups"

// rescueStrays is a shell snippet that moves such snapshots to where they belong.
func rescueStrays(dir string) string {
	return fmt.Sprintf(`for f in "$HOME"/%[1]setcd-snap-*.db; do if [ -f "$f" ]; then sudo mkdir -p %[2]s; sudo mv -n "$f" %[2]s/"${f##*/%[1]s}"; fi; done; `, strayPrefix, shellEscape(dir))
}

// GatherSnapshots lists the snapshots on all control planes. Copies of one
// snapshot have the same name. A control plane that does not answer is left
// out as long as another one does.
func GatherSnapshots(cfg core.Config) (SnapshotData, error) {
	dir, ips := backupDir(cfg), ControlPlanes(cfg)
	outs, errs := onAll(ips, func(ip string) (string, error) {
		return vm(cfg, ip, rescueStrays(dir)+fmt.Sprintf("sudo ls -1 --time-style='+%%s' -l %s 2>/dev/null || true", shellEscape(dir)))
	})
	byName := map[string]*SnapshotEntry{}
	answered := 0
	for i, ip := range ips {
		if errs[i] != nil {
			continue
		}
		answered++
		for _, e := range parseList(outs[i]) {
			known := byName[e.Name]
			if known == nil {
				known = &e
				byName[e.Name] = known
			}
			known.On = append(known.On, ip)
		}
	}
	if answered == 0 {
		return SnapshotData{}, fmt.Errorf("list snapshots on %s: %w", ips[0], errs[0])
	}
	entries := make([]SnapshotEntry, 0, len(byName))
	for _, e := range byName {
		entries = append(entries, *e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].ModTime.Equal(entries[j].ModTime) {
			return entries[i].ModTime.After(entries[j].ModTime)
		}
		return entries[i].Name > entries[j].Name
	})
	return SnapshotData{BackupDir: dir, Snapshots: entries}, nil
}

// parseList reads the output of ls -l --time-style=+%s:
// perms links owner group size epoch name
func parseList(out string) []SnapshotEntry {
	var entries []SnapshotEntry
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 7 || !strings.HasSuffix(fields[len(fields)-1], ".db") {
			continue
		}
		size, _ := strconv.ParseInt(fields[4], 10, 64)
		epoch, _ := strconv.ParseInt(fields[5], 10, 64)
		entries = append(entries, SnapshotEntry{Name: fields[len(fields)-1], Size: size, ModTime: time.Unix(epoch, 0)})
	}
	return entries
}

// CreateSnapshot saves etcd on every control plane, each one its own copy.
// One copy is enough for success, the missing ones are named.
func CreateSnapshot(cfg core.Config, onLine func(string)) error {
	dir, ips := backupDir(cfg), ControlPlanes(cfg)
	name := fmt.Sprintf("etcd-snap-%s.db", time.Now().UTC().Format("20060102-150405"))
	onLine(fmt.Sprintf("→ Saving %s on %s", remotePath(dir, name), strings.Join(ips, ", ")))
	outs, errs := onAll(ips, func(ip string) (string, error) {
		return vm(cfg, ip, upload(SaveScript, SaveScriptPath)+fmt.Sprintf(" && sudo %s %s 0 %s 2>&1", SaveScriptPath, shellEscape(dir), name))
	})
	saved := 0
	for i, ip := range ips {
		if errs[i] == nil {
			saved++
			onLine("  ✓ " + ip)
			continue
		}
		onLine(fmt.Sprintf("  ⚠ %s: no copy: %s", ip, reason(outs[i], errs[i])))
	}
	if saved == 0 {
		return fmt.Errorf("etcd snapshot: %s", reason(outs[0], errs[0]))
	}
	onLine(fmt.Sprintf("✓ Snapshot saved: %s (%d of %d control planes)", name, saved, len(ips)))
	return nil
}

// DeleteSnapshot removes all copies of a snapshot.
func DeleteSnapshot(cfg core.Config, snapName string) error {
	entry, dir, err := find(cfg, snapName)
	if err != nil {
		return err
	}
	outs, errs := onAll(entry.On, func(ip string) (string, error) {
		return vm(cfg, ip, "sudo rm -f "+shellEscape(remotePath(dir, snapName)))
	})
	for i, err := range errs {
		if err != nil {
			return fmt.Errorf("%s was not deleted on %s: %s", snapName, entry.On[i], reason(outs[i], err))
		}
	}
	return nil
}

// find looks a snapshot up by name; an empty name picks the newest.
func find(cfg core.Config, name string) (SnapshotEntry, string, error) {
	if name != "" && !validName.MatchString(name) {
		return SnapshotEntry{}, "", fmt.Errorf("invalid snapshot name: %q", name)
	}
	data, err := GatherSnapshots(cfg)
	if err != nil {
		return SnapshotEntry{}, "", err
	}
	for _, e := range data.Snapshots {
		if name == "" || e.Name == name {
			return e, data.BackupDir, nil
		}
	}
	if name == "" {
		return SnapshotEntry{}, "", fmt.Errorf("no etcd snapshot found in %s — create one first (etcd-snap create)", data.BackupDir)
	}
	return SnapshotEntry{}, "", fmt.Errorf("snapshot %s not found in %s", name, data.BackupDir)
}

// ControlPlanes returns the addresses of the control-plane VMs. External ones
// are not among them: proxkube has no SSH access there.
func ControlPlanes(cfg core.Config) []string {
	ips := make([]string, max(cfg.CPCount, 1))
	for i := range ips {
		ips[i] = core.IncrementIPv4(cfg.CPIPStart, i)
	}
	return ips
}

func backupDir(cfg core.Config) string {
	if cfg.ETCDBackupDir == "" {
		return "/var/lib/etcd-backups"
	}
	return cfg.ETCDBackupDir
}

// onAll runs f for all addresses at the same time.
func onAll(ips []string, f func(ip string) (string, error)) ([]string, []error) {
	outs, errs := make([]string, len(ips)), make([]error, len(ips))
	var wg sync.WaitGroup
	for i, ip := range ips {
		wg.Go(func() { outs[i], errs[i] = f(ip) })
	}
	wg.Wait()
	return outs, errs
}

// upload is a shell snippet that puts a script on the node.
func upload(script, to string) string {
	return fmt.Sprintf("echo '%s' | base64 -d | sudo tee %s >/dev/null && sudo chmod 755 %s", base64.StdEncoding.EncodeToString([]byte(script)), to, to)
}

// reason is the last line a command printed, or its error when it printed none.
func reason(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	return err.Error()
}

// VerifySnapshot proves that a snapshot can actually be restored: it prints
// `etcdutl snapshot status` and restores the file into a throw-away data dir
// under /tmp on a control plane that has it (the live etcd is not touched), then
// deletes that dir. An empty snapName picks the newest snapshot.
func VerifySnapshot(cfg core.Config, snapName string, onLine func(string)) error {
	entry, dir, err := find(cfg, snapName)
	if err != nil {
		return err
	}
	snapName = entry.Name
	cp := entry.On[0]
	onLine(fmt.Sprintf("→ Checking %s on %s…", remotePath(dir, snapName), cp))
	etcdImage, err := vm(cfg, cp, "sudo awk '/image:/ {print $2; exit}' /etc/kubernetes/manifests/etcd.yaml")
	if etcdImage = strings.TrimSpace(etcdImage); err != nil || etcdImage == "" {
		return fmt.Errorf("could not determine etcd image from /etc/kubernetes/manifests/etcd.yaml on %s", cp)
	}
	ts := time.Now().UTC().Format("20060102-150405")
	target := "/tmp/proxkube-etcd-verify-" + ts
	run := func(label, etcdutlArgs string) (string, error) {
		cmd := fmt.Sprintf("sudo ctr -n k8s.io run --rm "+
			"--mount type=bind,src=%s,dst=/backups,options=rbind:ro "+
			"--mount type=bind,src=/tmp,dst=/hosttmp,options=rbind:rw "+
			"%s proxkube-etcd-verify-%s-%s etcdutl %s",
			shellEscape(dir), shellEscape(etcdImage), label, ts, etcdutlArgs)
		return vm(cfg, cp, cmd)
	}
	defer func() { _, _ = vm(cfg, cp, "sudo rm -rf "+shellEscape(target)) }()

	onLine("→ etcdutl snapshot status…")
	out, err := run("status", "snapshot status /backups/"+shellEscape(snapName)+" -w table")
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			onLine("  " + l)
		}
	}
	if err != nil {
		return fmt.Errorf("snapshot status: %w", err)
	}
	onLine("→ Test restore into " + target + " (live etcd untouched)…")
	out, err = run("restore", "snapshot restore /backups/"+shellEscape(snapName)+" --data-dir /hosttmp/"+path.Base(target))
	if err != nil {
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			onLine("  " + l)
		}
		return fmt.Errorf("test restore failed — this snapshot is NOT usable: %w", err)
	}
	onLine(fmt.Sprintf("✓ Snapshot %s is readable and restorable.", snapName))
	return nil
}

func shellEscape(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
