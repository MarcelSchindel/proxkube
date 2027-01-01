// Package ssh provides helpers for running commands on cluster VMs and the
// Proxmox host over SSH without shelling out to a subprocess shell layer.
// All functions are thin wrappers around the system `ssh` binary; they do not
// import any Proxmox or Kubernetes client packages.
package ssh

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Run executes remoteCommand on the Proxmox host (ProxmoxHost) as ProxmoxUser
// and returns the combined stdout+stderr output.
func Run(cfg core.Config, remoteCommand string) (string, error) {
	return runArgs([]string{
		"-i", cfg.ProxmoxSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "ConnectTimeout=10",
		fmt.Sprintf("%s@%s", cfg.ProxmoxUser, cfg.ProxmoxHost),
		remoteCommand,
	})
}

// ViaHost reports whether the cluster VMs are only reachable through the
// Proxmox host: on a Hetzner server they live in a private network behind it.
func ViaHost(cfg core.Config) bool {
	return strings.EqualFold(strings.TrimSpace(cfg.EnvString("DEPLOY_TARGET")), "hetzner") &&
		strings.TrimSpace(cfg.EnvString("HETZNER_PUBLIC_IP")) != ""
}

// proxyCommand builds the jump through the Proxmox host. ssh's own -J would
// neither use our key nor find ssh.exe on every Windows version.
func proxyCommand(cfg core.Config) string {
	bin, err := exec.LookPath("ssh")
	if err != nil {
		bin = "ssh"
	}
	return fmt.Sprintf(`"%s" -i "%s" -o StrictHostKeyChecking=accept-new -o LogLevel=ERROR -o BatchMode=yes -o ConnectTimeout=15 -W %%h:%%p %s@%s`,
		bin, cfg.ProxmoxSSHKey, cfg.ProxmoxUser, cfg.ProxmoxHost)
}

// WaitVM waits until the SSH port of a VM answers – asked from the Proxmox
// host when the VM is only reachable from there.
func WaitVM(ctx context.Context, cfg core.Config, ip string, timeout, interval time.Duration) error {
	if !ViaHost(cfg) {
		return core.WaitForTCP(ctx, ip, 22, timeout, interval)
	}
	deadline := time.Now().Add(timeout)
	for {
		out, err := Run(cfg, fmt.Sprintf("timeout 4 bash -c '</dev/tcp/%s/22' 2>/dev/null && echo open || echo closed", ip))
		if err == nil && strings.Contains(out, "open") {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout after %s: %s does not answer on port 22", timeout, ip)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

// VMOptions returns the SSH flags needed to reach a cluster VM at ip.
func VMOptions(cfg core.Config, ip string) []string {
	user := strings.TrimSpace(cfg.TemplateUser)
	if user == "" {
		user = "ubuntu"
	}
	opts := []string{
		"-i", cfg.ProxmoxSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=30",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=4",
	}
	if ViaHost(cfg) {
		opts = append(opts, "-o", "ProxyCommand="+proxyCommand(cfg))
	}
	return append(opts, fmt.Sprintf("%s@%s", user, ip))
}

// VM runs remoteCommand on the cluster VM at ip and returns combined output.
func VM(cfg core.Config, ip, remoteCommand string) (string, error) {
	return runArgs(append(VMOptions(cfg, ip), remoteCommand))
}

// VMCtx is like VM but honours context cancellation.
func VMCtx(ctx context.Context, cfg core.Config, ip, remoteCommand string) (string, error) {
	return runArgsCtx(ctx, append(VMOptions(cfg, ip), remoteCommand))
}

// VMStream runs remoteCommand on the cluster VM at ip and calls onLine for
// each output line as it arrives.  The remote command must merge stderr into
// stdout (append 2>&1) so there is only one output stream.
func VMStream(ctx context.Context, cfg core.Config, ip, remoteCommand string, onLine func(string)) error {
	args := append(VMOptions(cfg, ip), remoteCommand)
	r, w, err := os.Pipe()
	if err != nil {
		_, e := VMCtx(ctx, cfg, ip, remoteCommand)
		return e
	}
	cmd := exec.CommandContext(ctx, "ssh", args...)
	cmd.Stdout = w
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		w.Close()
		r.Close()
		return err
	}
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
		w.Close()
	}()
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		onLine(scanner.Text())
	}
	r.Close()
	return <-doneCh
}

// Upload runs remoteCommand on a VM with content as its standard input. A file
// does not fit into the command itself: its length is limited.
func Upload(cfg core.Config, ip, remoteCommand string, content io.Reader) error {
	cmd := exec.Command("ssh", append(VMOptions(cfg, ip), remoteCommand)...)
	cmd.Stdin = content
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", ip, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Download writes the output of remoteCommand on a VM to w.
func Download(cfg core.Config, ip, remoteCommand string, w io.Writer) error {
	cmd := exec.Command("ssh", append(VMOptions(cfg, ip), remoteCommand)...)
	var msg strings.Builder
	cmd.Stdout, cmd.Stderr = w, &msg
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w: %s", ip, err, strings.TrimSpace(msg.String()))
	}
	return nil
}

// Pipe streams the output of fromCmd on one VM into toCmd on another one. The
// VMs have no access to each other, the data takes the way over this computer.
func Pipe(cfg core.Config, fromIP, fromCmd, toIP, toCmd string) error {
	var fromErr, toErr strings.Builder
	from := exec.Command("ssh", append(VMOptions(cfg, fromIP), fromCmd)...)
	to := exec.Command("ssh", append(VMOptions(cfg, toIP), toCmd)...)
	from.Stderr, to.Stderr = &fromErr, &toErr
	r, err := from.StdoutPipe()
	if err != nil {
		return err
	}
	to.Stdin = r
	if err := from.Start(); err != nil {
		return err
	}
	toResult := to.Run()
	_ = r.Close() // ends the sender when the receiver gave up
	if err := from.Wait(); err != nil && toResult == nil {
		return fmt.Errorf("%s: %w: %s", fromIP, err, strings.TrimSpace(fromErr.String()))
	}
	if toResult != nil {
		return fmt.Errorf("%s: %w: %s", toIP, toResult, strings.TrimSpace(toErr.String()))
	}
	return nil
}

// ── low-level helpers ─────────────────────────────────────────────────────────

func runArgs(args []string) (string, error) { return runArgsCtx(context.Background(), args) }

func runArgsCtx(ctx context.Context, args []string) (string, error) {
	var buf strings.Builder
	cmd := exec.CommandContext(ctx, "ssh", args...)
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}
