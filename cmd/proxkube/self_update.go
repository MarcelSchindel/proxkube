package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	updateReleaseURL = "https://api.github.com/repos/MarcelSchindel/proxkube/releases/tags/latest"
	updateAsset      = "proxkube-linux-amd64"
)

// engineRelease is the part of the GitHub release the updater needs.
type engineRelease struct {
	Commit string // full commit SHA the binary was built from ("" if unknown)
	URL    string
	SHA256 string // hex
	Size   int64
}

// runSelfUpdate replaces the running binary with the latest release. The
// repository is public, so this needs neither the GitHub CLI nor a login.
func runSelfUpdate(args []string) error {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return errors.New("update: only available for Linux amd64 – on Windows, proxkube Desktop updates the engine")
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("update: resolve binary path: %w", err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return fmt.Errorf("update: resolve binary path: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	rel, err := fetchEngineRelease(ctx, updateReleaseURL)
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}

	fmt.Printf("Installed: %s\n", versionString())
	if commit != "" && strings.HasPrefix(rel.Commit, commit) && !hasFlag(args, "--force") {
		fmt.Println("Already up to date.")
		return nil
	}

	fmt.Printf("Downloading the latest release (%d MB) …\n", rel.Size/1_000_000)
	tmp, err := os.MkdirTemp("", "proxkube-update-*")
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	defer os.RemoveAll(tmp)
	src := filepath.Join(tmp, updateAsset)
	if err := downloadVerified(ctx, rel.URL, rel.SHA256, src); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	if err := installBinary(src, exe); err != nil {
		return fmt.Errorf("update: install %s: %w", exe, err)
	}

	out, err := exec.Command(exe, "version").Output()
	if err != nil {
		return fmt.Errorf("update: installed binary does not start: %w", err)
	}
	fmt.Printf("Updated:   %s\n", strings.TrimSpace(string(out)))
	return nil
}

func httpGet(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "proxkube")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", req.URL.Host, resp.Status)
	}
	return resp, nil
}

// release.yml writes "Version: <commit sha>" into the release notes.
var releaseCommitRe = regexp.MustCompile(`(?m)^Version: ([0-9a-f]{40})\s*$`)

func fetchEngineRelease(ctx context.Context, url string) (engineRelease, error) {
	resp, err := httpGet(ctx, url)
	if err != nil {
		return engineRelease{}, fmt.Errorf("look up latest release: %w", err)
	}
	defer resp.Body.Close()
	var r struct {
		Body   string `json:"body"`
		Assets []struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
			URL    string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return engineRelease{}, fmt.Errorf("read latest release: %w", err)
	}
	for _, a := range r.Assets {
		if a.Name != updateAsset {
			continue
		}
		sum, ok := strings.CutPrefix(a.Digest, "sha256:")
		if !ok {
			return engineRelease{}, fmt.Errorf("release asset %s has no SHA-256 checksum", a.Name)
		}
		rel := engineRelease{URL: a.URL, SHA256: sum, Size: a.Size}
		if m := releaseCommitRe.FindStringSubmatch(r.Body); m != nil {
			rel.Commit = m[1]
		}
		return rel, nil
	}
	return engineRelease{}, fmt.Errorf("the latest release has no %s (a new build may be uploading – try again in a minute)", updateAsset)
}

// downloadVerified writes url to dst (executable) and checks its SHA-256.
func downloadVerified(ctx context.Context, url, sum, dst string) error {
	resp, err := httpGet(ctx, url)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("download: checksum mismatch (got %s, want %s) – nothing was changed", got, sum)
	}
	return nil
}

// installBinary replaces exe with src. Without write access to the directory
// (e.g. /usr/local/bin as a normal user) it asks for the password via sudo.
func installBinary(src, exe string) error {
	err := replaceFile(src, exe)
	if !errors.Is(err, os.ErrPermission) {
		return err
	}
	sudo, lookErr := exec.LookPath("sudo")
	if lookErr != nil {
		return fmt.Errorf("%w (run as root)", err)
	}
	fmt.Printf("No write access to %s – using sudo\n", filepath.Dir(exe))
	cmd := exec.Command(sudo, "install", "-m", "0755", src, exe)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// replaceFile copies src next to dst and renames it into place: atomic, safe
// while dst is running, and independent of /tmp being another filesystem.
func replaceFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	stage, err := os.CreateTemp(filepath.Dir(dst), ".proxkube-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	_, err = io.Copy(stage, in)
	if err == nil {
		err = stage.Chmod(0o755)
	}
	if cerr := stage.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(stage.Name(), dst)
}
