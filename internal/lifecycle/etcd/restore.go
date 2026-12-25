package etcd

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

//go:embed scripts/restore.sh
var restoreFile string

var restoreScript = core.UnixLines(restoreFile)

const restoreScriptPath = "/usr/local/bin/proxkube-restore-etcd.sh"

// replaced by tests
var (
	pipe    = sshpkg.Pipe
	waitAPI = waitForAPI
)

// restore is one run of RestoreSnapshot. All control planes take each step
// together, so they never run on different data.
type restore struct {
	cfg    core.Config
	id     string
	ips    []string
	onLine func(string)
}

// RestoreSnapshot rolls the cluster state back to a previously-taken snapshot,
// on one control plane or on several.
// DESTRUCTIVE: anything written after the snapshot time is lost.
//
// The new data is prepared while the cluster keeps running. When something
// fails after the control plane was stopped, the old data comes back.
func RestoreSnapshot(cfg core.Config, snapName string, onLine func(string)) error {
	if snapName == "" {
		return fmt.Errorf("snapshot name is required")
	}
	entry, dir, err := find(cfg, snapName)
	if err != nil {
		return err
	}
	r := &restore{cfg: cfg, id: time.Now().UTC().Format("20060102-150405"), ips: ControlPlanes(cfg), onLine: onLine}

	onLine(fmt.Sprintf("→ Checking %d control plane(s)…", len(r.ips)))
	if err := r.install(); err != nil {
		return err
	}
	if err := r.finishLeftovers(); err != nil {
		return err
	}
	members, err := r.members()
	if err != nil {
		return err
	}
	if err := r.prepare(entry, dir, members); err != nil {
		_, _ = r.step("clean")
		return fmt.Errorf("nothing was changed: %w", err)
	}
	if err := r.swap(); err != nil {
		return r.undo(err)
	}
	onLine("→ Starting the control plane…")
	if _, err := r.step("start-rest"); err != nil {
		return err
	}
	if err := waitAPI(cfg); err != nil {
		return err
	}
	if _, err := r.step("clean"); err != nil {
		onLine("  ⚠ " + err.Error())
	}
	onLine("")
	onLine("✓ etcd restored from " + snapName)
	onLine("  previous data: /var/lib/etcd-prerestore-" + r.id + " on every control plane")
	onLine("  pod state may take 1-2 minutes to reconcile.")
	return nil
}

func (r *restore) install() error {
	outs, errs := onAll(r.ips, func(ip string) (string, error) { return vm(r.cfg, ip, upload(restoreScript, restoreScriptPath)) })
	return firstError("all control planes must be running", r.ips, outs, errs)
}

func (r *restore) step(name string, args ...string) ([]string, error) {
	return r.stepFor(r.id, name, args...)
}

func (r *restore) stepFor(id, name string, args ...string) ([]string, error) {
	cmd := fmt.Sprintf("sudo %s %s %s", restoreScriptPath, name, id)
	for _, a := range args {
		cmd += " " + shellEscape(a)
	}
	outs, errs := onAll(r.ips, func(ip string) (string, error) { return vm(r.cfg, ip, cmd+" 2>&1") })
	return outs, firstError(name, r.ips, outs, errs)
}

func firstError(what string, ips, outs []string, errs []error) error {
	for i, err := range errs {
		if err != nil {
			return fmt.Errorf("%s: %s: %s", what, ips[i], reason(outs[i], err))
		}
	}
	return nil
}

// finishLeftovers ends a restore that was interrupted, for example because this
// computer went to sleep: back to the old data.
func (r *restore) finishLeftovers() error {
	outs, err := r.step("leftover")
	if err != nil {
		return err
	}
	open := map[string]bool{}
	for _, f := range lines(outs) {
		if len(f) == 2 && (f[0] == "OPEN" || f[0] == "DONE") {
			open[f[1]] = open[f[1]] || f[0] == "OPEN"
		}
	}
	for id, unfinished := range open {
		if unfinished {
			r.onLine("→ Undoing the interrupted restore " + id + "…")
			if _, err := r.stepFor(id, "undo"); err != nil {
				return err
			}
			if _, err := r.stepFor(id, "wait-etcd"); err != nil {
				return err
			}
		}
		if _, err := r.stepFor(id, "clean"); err != nil {
			return err
		}
	}
	return nil
}

// members returns the --initial-cluster value: name=peer address of each one.
func (r *restore) members() (string, error) {
	outs, err := r.step("member")
	if err != nil {
		return "", err
	}
	var all []string
	count := 0
	for _, f := range lines(outs) {
		switch {
		case len(f) == 2 && f[0] == "MEMBER":
			all = append(all, f[1])
			r.onLine("  ✓ " + f[1])
		case len(f) == 2 && f[0] == "COUNT":
			n := 0
			_, _ = fmt.Sscan(f[1], &n)
			count = max(count, n)
		}
	}
	if len(all) != len(r.ips) {
		return "", fmt.Errorf("found %d etcd members on %d control planes", len(all), len(r.ips))
	}
	if count > len(all) {
		return "", fmt.Errorf("etcd has %d members, but proxkube only reaches %d of them. Remove external control planes before a restore", count, len(all))
	}
	return strings.Join(all, ","), nil
}

func (r *restore) prepare(entry SnapshotEntry, dir, members string) error {
	src, file := entry.On[0], shellEscape(remotePath(dir, entry.Name))
	r.onLine(fmt.Sprintf("→ Copying %s from %s to all control planes…", entry.Name, src))
	out, err := vm(r.cfg, src, "sudo sha256sum "+file)
	sum := strings.Fields(out)
	if err != nil || len(sum) == 0 || len(sum[0]) != 64 {
		return fmt.Errorf("read %s on %s: %s", entry.Name, src, strings.TrimSpace(out))
	}
	// all members need the very same file, their own copies differ in details
	to := "/var/lib/proxkube-restore-" + r.id + ".db"
	outs, errs := onAll(r.ips, func(ip string) (string, error) {
		if ip == src {
			return vm(r.cfg, ip, fmt.Sprintf("sudo cp %s %s", file, to))
		}
		return "", pipe(r.cfg, src, "sudo gzip -1c "+file, ip, fmt.Sprintf("gunzip -c | sudo tee %s >/dev/null", to))
	})
	if err := firstError("copy", r.ips, outs, errs); err != nil {
		return err
	}
	r.onLine("→ Preparing the new data (the cluster keeps running)…")
	_, err = r.step("prepare", sum[0], members)
	return err
}

func (r *restore) swap() error {
	for _, s := range []struct{ step, text string }{
		{"stop", "→ Stopping the control plane (apps keep running)…"},
		{"swap", "→ Swapping the data…"},
		{"start-etcd", "→ Starting etcd…"},
		{"wait-etcd", "→ Waiting for etcd to become healthy…"},
	} {
		r.onLine(s.text)
		if _, err := r.step(s.step); err != nil {
			return err
		}
	}
	return nil
}

func (r *restore) undo(cause error) error {
	r.onLine("✗ " + cause.Error())
	r.onLine("→ Going back to the data from before…")
	_, err := r.step("undo")
	if err == nil {
		_, err = r.step("wait-etcd")
	}
	if err == nil {
		err = waitAPI(r.cfg)
	}
	if err != nil {
		return errors.Join(cause, fmt.Errorf("going back failed too: %w. The old data is in /var/lib/etcd or /var/lib/etcd-prerestore-%s. Start the restore again to repeat the way back", err, r.id))
	}
	_, _ = r.step("clean")
	return fmt.Errorf("the cluster is back in the state before the restore: %w", cause)
}

func waitForAPI(cfg core.Config) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	for range 60 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err = client.Discovery().RESTClient().Get().AbsPath("/healthz").DoRaw(ctx)
		cancel()
		if err == nil {
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("API server did not respond to /healthz within 120s: %w", err)
}

// lines splits the output of all control planes into the fields of each line.
func lines(outs []string) [][]string {
	var all [][]string
	for _, o := range outs {
		for _, l := range strings.Split(o, "\n") {
			all = append(all, strings.Fields(l))
		}
	}
	return all
}
