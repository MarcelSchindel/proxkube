package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	updateRepo    = "MarcelSchindel/proxkube"
	updateRelease = "latest"
	updateAsset   = "proxkube-linux-amd64"
)

func runSelfUpdate(args []string) error {
	watchOnly := hasFlag(args, "--watch-only")
	downloadOnly := hasFlag(args, "--download-only")

	fmt.Println("proxkube updater")
	fmt.Println()

	// ── 1. git pull repo if found ─────────────────────────────────────────────
	if !downloadOnly {
		if repoDir := findRepoDir(); repoDir != "" {
			fmt.Printf("==> Updating repo (%s)\n", repoDir)
			cmd := exec.Command("git", "-C", repoDir, "pull", "--ff-only")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			_ = cmd.Run()
			fmt.Println()
		}
	}

	// ── 2. watch latest Actions run live ─────────────────────────────────────
	if !downloadOnly {
		if err := watchLatestRun(); err != nil {
			fmt.Printf("  warn: %v\n", err)
		}
		fmt.Println()
	}

	// ── 3. download + install binary ─────────────────────────────────────────
	if !watchOnly {
		if err := downloadAndInstall(); err != nil {
			return err
		}
	}

	return nil
}

func findRepoDir() string {
	home := os.Getenv("HOME")
	candidates := []string{
		filepath.Join(home, "proxkube"),
		"/opt/proxkube",
		"/proxkube-go",
		filepath.Join(home, "proxkube-go"),
		"/opt/proxkube-go",
	}
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
	}
	return ""
}

func watchLatestRun() error {
	// get latest run ID
	out, err := exec.Command("gh", "run", "list",
		"--repo", updateRepo,
		"--limit", "1",
		"--json", "databaseId,status",
		"--jq", ".[0] | \"\\(.databaseId) \\(.status)\"",
	).Output()
	if err != nil {
		return fmt.Errorf("gh run list: %w", err)
	}

	parts := strings.Fields(strings.TrimSpace(string(out)))
	if len(parts) < 2 {
		fmt.Println("  No Actions run found — skipping watch.")
		return nil
	}
	runID, status := parts[0], parts[1]

	if status == "completed" {
		fmt.Printf("==> Latest Actions run #%s already completed\n", runID)
		return nil
	}

	fmt.Printf("==> Watching GitHub Actions run #%s\n", runID)
	fmt.Printf("    https://github.com/%s/actions/runs/%s\n\n", updateRepo, runID)

	cmd := exec.Command("gh", "run", "watch", runID, "--repo", updateRepo, "--exit-status")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build failed: %w", err)
	}
	fmt.Println()
	fmt.Println("  Build succeeded!")
	return nil
}

func downloadAndInstall() error {
	// resolve install target (current binary path)
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve binary path: %w", err)
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return fmt.Errorf("eval symlinks: %w", err)
	}

	fmt.Println("==> Downloading latest release")
	fmt.Printf("    repo    : %s\n", updateRepo)
	fmt.Printf("    release : %s\n", updateRelease)
	fmt.Printf("    target  : %s\n\n", exe)

	tmp, err := os.MkdirTemp("", "proxkube-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	cmd := exec.Command("gh", "release", "download", updateRelease,
		"--repo", updateRepo,
		"--pattern", updateAsset,
		"--dir", tmp,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("gh release download: %w", err)
	}

	src := filepath.Join(tmp, updateAsset)
	if err := os.Chmod(src, 0o755); err != nil {
		return err
	}

	// Try atomic rename first — works on same filesystem and is safe even
	// while the running binary occupies the target inode (Linux unlinks
	// the old inode without affecting the running process).
	if err := os.Rename(src, exe); err == nil {
		// success
	} else if !errors.Is(err, syscall.EXDEV) {
		return fmt.Errorf("install binary (try running as root): %w", err)
	} else {
		// /tmp on tmpfs vs /usr/local/bin on root-fs is a common Proxmox
		// layout — rename(2) returns EXDEV across filesystems. Fall back
		// to copy-into-tempfile-next-to-target then rename within the
		// destination directory (still atomic, still safe-while-running).
		dstDir := filepath.Dir(exe)
		stage, err := os.CreateTemp(dstDir, ".proxkube-update-*")
		if err != nil {
			return fmt.Errorf("install binary (try running as root): create staging file in %s: %w", dstDir, err)
		}
		stagePath := stage.Name()
		// Best-effort cleanup if anything below fails before the rename.
		defer func() { _ = os.Remove(stagePath) }()
		in, err := os.Open(src)
		if err != nil {
			stage.Close()
			return fmt.Errorf("install binary: open downloaded artifact: %w", err)
		}
		if _, err := io.Copy(stage, in); err != nil {
			in.Close()
			stage.Close()
			return fmt.Errorf("install binary: copy to %s: %w", stagePath, err)
		}
		in.Close()
		if err := stage.Chmod(0o755); err != nil {
			stage.Close()
			return fmt.Errorf("install binary: chmod %s: %w", stagePath, err)
		}
		if err := stage.Close(); err != nil {
			return fmt.Errorf("install binary: close %s: %w", stagePath, err)
		}
		if err := os.Rename(stagePath, exe); err != nil {
			return fmt.Errorf("install binary: rename %s → %s: %w", stagePath, exe, err)
		}
	}

	fmt.Println()
	out, _ := exec.Command(exe, "version").Output()
	fmt.Printf("  Installed: %s\n", strings.TrimSpace(string(out)))
	return nil
}
