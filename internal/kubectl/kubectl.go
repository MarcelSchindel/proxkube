// Package kubectl provides thin wrappers around the kubectl binary for
// operations where client-go adds no value: apply, drain, rollout, etc.
// For simple CRUD on core resources callers should use client-go directly.
package kubectl

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
)

// Run executes kubectl with the given args and returns combined stdout+stderr.
func Run(cfg core.Config, args ...string) (string, error) {
	return RunTimeout(cfg, 0, args...)
}

// RunTimeout is like Run but fails after the given duration (0 means no timeout).
func RunTimeout(cfg core.Config, timeout time.Duration, args ...string) (string, error) {
	var (
		ctx    context.Context
		cancel context.CancelFunc
	)
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(context.Background(), timeout)
		defer cancel()
	} else {
		ctx, cancel = context.WithCancel(context.Background())
		defer cancel()
	}
	all := argsWithKubeconfig(cfg, args...)
	cmd := exec.CommandContext(ctx, "kubectl", all...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if timeout > 0 && ctx.Err() != nil {
		return "", fmt.Errorf("kubectl timed out after %s", timeout)
	}
	return strings.TrimSpace(buf.String()), err
}

// Apply pipes yaml into `kubectl apply -f -`.
func Apply(cfg core.Config, yaml string) error {
	all := argsWithKubeconfig(cfg, "apply", "-f", "-")
	cmd := exec.Command("kubectl", all...)
	cmd.Stdin = strings.NewReader(yaml)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// Surface kubectl's actual error message — without this the caller
		// sees only 'exit status 1' which is useless for debugging
		// validation/RBAC/CRD-not-yet-installed kinds of failures.
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return err
		}
		return fmt.Errorf("kubectl apply: %w: %s", err, msg)
	}
	return nil
}

// ApplyManifest renders the named embedded manifest template with vars and
// pipes the result into kubectl apply.
func ApplyManifest(cfg core.Config, name string, vars any) error {
	rendered, err := manifest.Render(name, vars)
	if err != nil {
		return err
	}
	return Apply(cfg, rendered)
}

// Args prepends --kubeconfig when KubeconfigPath is set and returns the full
// argument slice ready to pass to exec.Command("kubectl", ...).
func Args(cfg core.Config, args ...string) []string {
	return argsWithKubeconfig(cfg, args...)
}

// argsWithKubeconfig prepends --kubeconfig when KubeconfigPath is set.
func argsWithKubeconfig(cfg core.Config, args ...string) []string {
	if cfg.KubeconfigPath != "" {
		return append([]string{"--kubeconfig", cfg.KubeconfigPath}, args...)
	}
	return args
}
