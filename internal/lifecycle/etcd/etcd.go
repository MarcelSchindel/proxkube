// Package etcd manages etcd snapshot creation, listing, deletion, and restore
// for kubeadm-managed Kubernetes clusters.
package etcd

import (
	"context"
	"fmt"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/core"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// SnapshotEntry describes a single etcd snapshot file on the control-plane node.
type SnapshotEntry struct {
	Name    string
	Size    int64
	ModTime time.Time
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

// GatherSnapshots lists snapshot files on the first control-plane node via SSH.
func GatherSnapshots(cfg core.Config) (SnapshotData, error) {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	dir := cfg.ETCDBackupDir
	if dir == "" {
		dir = "/var/lib/etcd-backups"
	}

	out, err := sshpkg.VM(cfg, cp1, rescueStrays(dir)+fmt.Sprintf("sudo ls -1 --time-style='+%%s' -l %s 2>/dev/null || true", dir))
	if err != nil {
		return SnapshotData{}, fmt.Errorf("list snapshots on %s: %w", cp1, err)
	}

	var entries []SnapshotEntry
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "total") {
			continue
		}
		fields := strings.Fields(line)
		// ls -l --time-style='+%s' fields: perms links owner group size epoch name
		if len(fields) < 7 {
			continue
		}
		name := fields[len(fields)-1]
		if !strings.HasSuffix(name, ".db") {
			continue
		}
		size, _ := strconv.ParseInt(fields[4], 10, 64)
		epoch, _ := strconv.ParseInt(fields[5], 10, 64)
		entries = append(entries, SnapshotEntry{
			Name:    name,
			Size:    size,
			ModTime: time.Unix(epoch, 0),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ModTime.After(entries[j].ModTime)
	})
	return SnapshotData{BackupDir: dir, Snapshots: entries}, nil
}

// CreateSnapshot runs etcdctl snapshot save via kubectl exec into the etcd pod,
// then moves the file to the backup directory on the host. Calls onLine for
// live progress output.
func CreateSnapshot(cfg core.Config, onLine func(string)) error {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	dir := cfg.ETCDBackupDir
	if dir == "" {
		dir = "/var/lib/etcd-backups"
	}
	snapName := fmt.Sprintf("etcd-snap-%s.db", time.Now().UTC().Format("20060102-150405"))
	snapPath := remotePath(dir, snapName)

	onLine("→ Locating etcd pod…")
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return fmt.Errorf("k8s client: %w", err)
	}
	listCtx, listCancel := context.WithTimeout(context.Background(), 15*time.Second)
	pods, err := client.CoreV1().Pods("kube-system").List(listCtx, metav1.ListOptions{
		LabelSelector: "component=etcd",
	})
	listCancel()
	if err != nil {
		return fmt.Errorf("find etcd pod: %w", err)
	}
	if len(pods.Items) == 0 {
		return fmt.Errorf("no etcd pod found in kube-system (label component=etcd)")
	}
	etcdPod := pods.Items[0].Name
	onLine(fmt.Sprintf("  pod: %s", etcdPod))

	if _, err := sshpkg.VM(cfg, cp1, fmt.Sprintf("sudo mkdir -p %s", dir)); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	// /var/lib/etcd is bind-mounted from the host into the etcd container;
	// a file written there inside the pod is immediately visible on the host.
	tmpSnap := "/var/lib/etcd/" + snapName
	etcdctlArgs := []string{
		"exec", "-n", "kube-system", etcdPod, "--",
		"etcdctl",
		"--endpoints=https://127.0.0.1:2379",
		"--cacert=/etc/kubernetes/pki/etcd/ca.crt",
		"--cert=/etc/kubernetes/pki/etcd/server.crt",
		"--key=/etc/kubernetes/pki/etcd/server.key",
		"snapshot", "save", tmpSnap,
	}

	onLine(fmt.Sprintf("→ Saving to %s on %s", snapPath, cp1))
	out, err := kctl.Run(cfg, etcdctlArgs...)
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			onLine("  " + l)
		}
	}
	if err != nil {
		return fmt.Errorf("etcdctl snapshot save: %w", err)
	}

	if _, err := sshpkg.VM(cfg, cp1, fmt.Sprintf("sudo mv %s %s", tmpSnap, snapPath)); err != nil {
		return fmt.Errorf("move snapshot to %s: %w", dir, err)
	}

	if szOut, szErr := sshpkg.VM(cfg, cp1, fmt.Sprintf("ls -lh %s", snapPath)); szErr == nil {
		onLine("  " + strings.TrimSpace(szOut))
	}

	onLine(fmt.Sprintf("✓ Snapshot saved: %s", snapName))
	return nil
}

// DeleteSnapshot removes a snapshot file on the first control-plane node.
func DeleteSnapshot(cfg core.Config, snapName string) error {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	dir := cfg.ETCDBackupDir
	if dir == "" {
		dir = "/var/lib/etcd-backups"
	}
	if !strings.HasSuffix(snapName, ".db") || strings.ContainsAny(snapName, "/\\") {
		return fmt.Errorf("invalid snapshot name: %q", snapName)
	}
	file := shellEscape(remotePath(dir, snapName))
	if _, err := sshpkg.VM(cfg, cp1, fmt.Sprintf("sudo test -f %s && sudo rm -f %s", file, file)); err != nil {
		return fmt.Errorf("%s was not deleted: %w", snapName, err)
	}
	return nil
}

// RestoreSnapshot rolls the cluster state back to a previously-taken snapshot.
// DESTRUCTIVE: anything written after the snapshot time is lost.
// Only supports single-CP clusters; returns an error for multi-CP.
func RestoreSnapshot(cfg core.Config, snapName string, onLine func(string)) error {
	if snapName == "" {
		return fmt.Errorf("snapshot name is required")
	}
	if !strings.HasSuffix(snapName, ".db") || strings.ContainsAny(snapName, "/\\") {
		return fmt.Errorf("invalid snapshot name: %q", snapName)
	}
	if cfg.CPCount > 1 {
		return fmt.Errorf("multi-control-plane restore is not yet automated (CPCount=%d)\n"+
			"Please follow the upstream runbook:\n"+
			"  https://kubernetes.io/docs/tasks/administer-cluster/configure-upgrade-etcd/#restoring-an-etcd-cluster",
			cfg.CPCount)
	}

	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	dir := cfg.ETCDBackupDir
	if dir == "" {
		dir = "/var/lib/etcd-backups"
	}
	snapPath := remotePath(dir, snapName)
	ts := time.Now().UTC().Format("20060102-150405")

	etcdImage, host, err := restoreProbe(cfg, cp1, snapPath, onLine)
	if err != nil {
		return err
	}

	apiBak := fmt.Sprintf("/tmp/kube-apiserver.yaml.prerestore-%s", ts)
	etcdBak := fmt.Sprintf("/tmp/etcd.yaml.prerestore-%s", ts)
	dataBak := fmt.Sprintf("/var/lib/etcd-prerestore-%s", ts)

	if err := restoreStopAndRestore(cfg, cp1, dir, snapName, etcdImage, host, ts, apiBak, etcdBak, dataBak, onLine); err != nil {
		return err
	}
	return restoreRestartAndWait(cfg, cp1, snapName, apiBak, etcdBak, dataBak, onLine)
}

// VerifySnapshot proves that a snapshot can actually be restored: it prints
// `etcdutl snapshot status` and restores the file into a throw-away data dir
// under /tmp on the first control plane (the live etcd is not touched), then
// deletes that dir. An empty snapName picks the newest snapshot.
func VerifySnapshot(cfg core.Config, snapName string, onLine func(string)) error {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	data, err := GatherSnapshots(cfg)
	if err != nil {
		return err
	}
	if snapName == "" {
		if len(data.Snapshots) == 0 {
			return fmt.Errorf("no etcd snapshot found in %s — create one first (etcd-snap create)", data.BackupDir)
		}
		snapName = data.Snapshots[0].Name
	}
	etcdImage, _, err := restoreProbe(cfg, cp1, remotePath(data.BackupDir, snapName), onLine)
	if err != nil {
		return err
	}
	ts := time.Now().UTC().Format("20060102-150405")
	target := "/tmp/proxkube-etcd-verify-" + ts
	run := func(label, etcdutlArgs string) (string, error) {
		cmd := fmt.Sprintf("sudo ctr -n k8s.io run --rm "+
			"--mount type=bind,src=%s,dst=/backups,options=rbind:ro "+
			"--mount type=bind,src=/tmp,dst=/hosttmp,options=rbind:rw "+
			"%s proxkube-etcd-verify-%s-%s etcdutl %s",
			shellEscape(data.BackupDir), shellEscape(etcdImage), label, ts, etcdutlArgs)
		return sshpkg.VM(cfg, cp1, cmd)
	}
	defer func() { _, _ = sshpkg.VM(cfg, cp1, "sudo rm -rf "+shellEscape(target)) }()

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

func restoreProbe(cfg core.Config, cp1, snapPath string, onLine func(string)) (etcdImage, host string, err error) {
	onLine(fmt.Sprintf("→ Verifying snapshot on %s…", cp1))
	if _, err = sshpkg.VM(cfg, cp1, fmt.Sprintf("sudo test -f %s", shellEscape(snapPath))); err != nil {
		return "", "", fmt.Errorf("snapshot file %s not found on %s: %w", snapPath, cp1, err)
	}
	onLine("  ✓ " + snapPath)

	onLine("→ Reading etcd container image from kubeadm manifest…")
	imgOut, err := sshpkg.VM(cfg, cp1,
		"sudo awk '/image:/ {print $2; exit}' /etc/kubernetes/manifests/etcd.yaml")
	if err != nil {
		return "", "", fmt.Errorf("read etcd manifest: %w", err)
	}
	etcdImage = strings.TrimSpace(imgOut)
	if etcdImage == "" {
		return "", "", fmt.Errorf("could not determine etcd image from /etc/kubernetes/manifests/etcd.yaml")
	}
	onLine("  image: " + etcdImage)

	hostOut, err := sshpkg.VM(cfg, cp1, "hostname")
	if err != nil {
		return "", "", fmt.Errorf("get hostname: %w", err)
	}
	host = strings.TrimSpace(hostOut)
	if host == "" {
		return "", "", fmt.Errorf("empty hostname returned from %s", cp1)
	}
	onLine("  member: " + host)
	return etcdImage, host, nil
}

func restoreStopAndRestore(cfg core.Config, cp1, dir, snapName, etcdImage, host, ts, apiBak, etcdBak, dataBak string, onLine func(string)) error {
	onLine("→ Stopping kube-apiserver (moving manifest aside)…")
	if _, err := sshpkg.VM(cfg, cp1,
		fmt.Sprintf("sudo mv /etc/kubernetes/manifests/kube-apiserver.yaml %s", shellEscape(apiBak))); err != nil {
		return fmt.Errorf("move apiserver manifest: %w", err)
	}

	onLine("→ Stopping etcd (moving manifest aside)…")
	if _, err := sshpkg.VM(cfg, cp1,
		fmt.Sprintf("sudo mv /etc/kubernetes/manifests/etcd.yaml %s", shellEscape(etcdBak))); err != nil {
		_, _ = sshpkg.VM(cfg, cp1,
			fmt.Sprintf("sudo mv %s /etc/kubernetes/manifests/kube-apiserver.yaml", shellEscape(apiBak)))
		return fmt.Errorf("move etcd manifest: %w", err)
	}

	onLine("→ Waiting for apiserver + etcd containers to exit…")
	if _, err := sshpkg.VM(cfg, cp1,
		"for i in $(seq 1 60); do "+
			"ps=$(sudo crictl ps --name 'etcd|kube-apiserver' 2>/dev/null | tail -n +2); "+
			"if [ -z \"$ps\" ]; then echo stopped; exit 0; fi; "+
			"sleep 1; done; echo timeout; exit 1"); err != nil {
		return fmt.Errorf("apiserver/etcd did not stop within 60s: %w", err)
	}

	onLine(fmt.Sprintf("→ Moving /var/lib/etcd → %s", dataBak))
	if _, err := sshpkg.VM(cfg, cp1,
		fmt.Sprintf("sudo mv /var/lib/etcd %s", shellEscape(dataBak))); err != nil {
		return fmt.Errorf("back up existing etcd data dir: %w", err)
	}

	onLine("→ Running etcdutl snapshot restore via ctr…")
	restoreCmd := fmt.Sprintf(
		"sudo ctr -n k8s.io run --rm "+
			"--mount type=bind,src=%s,dst=/backups,options=rbind:ro "+
			"--mount type=bind,src=/var/lib,dst=/hostvar-lib,options=rbind:rw "+
			"%s proxkube-etcd-restore-%s "+
			"etcdutl snapshot restore /backups/%s "+
			"--name %s "+
			"--initial-cluster %s=https://%s:2380 "+
			"--initial-advertise-peer-urls https://%s:2380 "+
			"--data-dir /hostvar-lib/etcd",
		shellEscape(dir), shellEscape(etcdImage), ts,
		shellEscape(snapName), shellEscape(host),
		shellEscape(host), cp1, cp1,
	)
	out, err := sshpkg.VM(cfg, cp1, restoreCmd)
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			onLine("  " + l)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr,
			"\nThe etcd manifest is at %s and /var/lib/etcd backup is at %s.\nFollow the upstream runbook to recover manually.\n",
			etcdBak, dataBak)
		return fmt.Errorf("etcdutl snapshot restore: %w", err)
	}

	if _, err := sshpkg.VM(cfg, cp1,
		"sudo chown -R root:root /var/lib/etcd && sudo chmod 700 /var/lib/etcd"); err != nil {
		return fmt.Errorf("fix /var/lib/etcd perms: %w", err)
	}
	return nil
}

func restoreRestartAndWait(cfg core.Config, cp1, snapName, apiBak, etcdBak, dataBak string, onLine func(string)) error {
	onLine("→ Restarting etcd static pod…")
	if _, err := sshpkg.VM(cfg, cp1,
		fmt.Sprintf("sudo mv %s /etc/kubernetes/manifests/etcd.yaml", shellEscape(etcdBak))); err != nil {
		return fmt.Errorf("restore etcd manifest: %w", err)
	}

	onLine("→ Waiting for etcd to become healthy…")
	if _, err := sshpkg.VM(cfg, cp1,
		"for i in $(seq 1 120); do "+
			"if sudo crictl ps --name etcd 2>/dev/null | tail -n +2 | grep -q Running; then echo up; exit 0; fi; "+
			"sleep 1; done; echo timeout; exit 1"); err != nil {
		return fmt.Errorf("etcd did not come up within 120s: %w", err)
	}

	onLine("→ Restarting kube-apiserver…")
	if _, err := sshpkg.VM(cfg, cp1,
		fmt.Sprintf("sudo mv %s /etc/kubernetes/manifests/kube-apiserver.yaml", shellEscape(apiBak))); err != nil {
		return fmt.Errorf("restore apiserver manifest: %w", err)
	}

	onLine("→ Waiting for API server to respond…")
	ok := false
	client, cErr := core.NewK8sClient(cfg)
	for i := 0; cErr == nil && i < 60; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, perr := client.Discovery().RESTClient().Get().AbsPath("/healthz").DoRaw(ctx)
		cancel()
		if perr == nil {
			ok = true
			break
		}
		time.Sleep(2 * time.Second)
	}
	if !ok {
		return fmt.Errorf("API server did not respond to /healthz within 120s")
	}

	onLine("")
	onLine(fmt.Sprintf("✓ etcd restored from %s", snapName))
	onLine(fmt.Sprintf("  previous data dir moved to %s on %s", dataBak, cp1))
	onLine("  pod state may take 1-2 minutes to reconcile.")
	return nil
}

func shellEscape(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
