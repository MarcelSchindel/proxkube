// Package ssh provides helpers for running commands on cluster VMs and the
// Proxmox host over SSH without shelling out to a subprocess shell layer.
// All functions are thin wrappers around the system `ssh` binary; they do not
// import any Proxmox or Kubernetes client packages.
package ssh

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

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

// VMOptions returns the SSH flags needed to reach a cluster VM at ip.
func VMOptions(cfg core.Config, ip string) []string {
	user := strings.TrimSpace(cfg.TemplateUser)
	if user == "" {
		user = "ubuntu"
	}
	return []string{
		"-i", cfg.ProxmoxSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=30",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=4",
		fmt.Sprintf("%s@%s", user, ip),
	}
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
