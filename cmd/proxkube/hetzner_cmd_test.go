package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// fakeHetzner provides a Robot service and an ssh program for server 7, which is
// already set up, and returns the new home directory.
func fakeHetzner(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("ssh-keygen"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs ssh-keygen and a shell script as ssh")
	}
	robot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "ws" || p != "robot-pw" || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"server":{"server_number":7,"server_ip":"192.0.2.7","product":"AX42","status":"ready","rescue":true}}`)
	}))
	t.Cleanup(robot.Close)

	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	fakeSSH := `#!/bin/bash
in=$(cat)
kh=$(printf '%s\n' "$@" | sed -n 's/^UserKnownHostsFile="\(.*\)"$/\1/p'); echo "192.0.2.7 ssh-ed25519 AAAAhost" > "$kh"
case "$*" in *@@JOB*) printf 'done\n\n@@JOB rc=0 alive=0\n'; exit ;; esac
case "$in" in
*"token add"*) printf 'node=pve\nram=64000\ncores=12\npool=380\npin=` + strings.Repeat("a", 64) + `\n{"value":"token-secret"}\n' ;;
*) printf 'kind=ours\nready=1\npve=1\nboot=x\n' ;;
esac
`
	for name, content := range map[string]string{"bin/ssh": fakeSSH, ".ssh/known_hosts": "192.0.2.7 ssh-ed25519 AAAAold\nother ssh-ed25519 AAAAother\n", ".config/proxkube/x": ""} {
		f := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("HETZNER_ROBOT_URL", robot.URL)
	t.Setenv("HETZNER_ROBOT_USER", "ws")
	t.Setenv("HETZNER_ROBOT_PASSWORD", "robot-pw")
	return home
}

// The machine is already set up, so this covers what the command adds around
// the provisioning: login, config, keys and what it prints.
func TestHetznerSetupWritesConfig(t *testing.T) {
	home := fakeHetzner(t)
	cfgPath := filepath.Join(home, "lab.env")

	out := captureStdout(t, func() {
		if err := run([]string{"--config", cfgPath, "hetzner", "setup", "--server", "7", "--name", "lab"}); err != nil {
			t.Error(err)
		}
	})
	if strings.Contains(out, "token-secret") || strings.Contains(out, "robot-pw") {
		t.Errorf("secret in the output:\n%s", out)
	}
	cfg, err := loadRuntimeConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClusterName != "lab" || cfg.ProxmoxHost != "192.0.2.7" || cfg.ProxmoxTokenSecret != "token-secret" || cfg.ProxmoxInsecureTLS ||
		cfg.WorkerCount != 1 && cfg.WorkerCount != 2 || cfg.EnvString("PROXMOX_BRIDGE") != "vmbr1" || cfg.EnvString("HETZNER_SERVER_NUMBER") != "7" {
		t.Errorf("config = %+v", cfg)
	}
	if b, _ := os.ReadFile(cfgPath); strings.Contains(string(b), "robot-pw") {
		t.Error("the Robot password was written to the cluster config")
	}
	known, _ := os.ReadFile(filepath.Join(home, ".ssh", "known_hosts"))
	if s := string(known); strings.Contains(s, "AAAAold") || !strings.Contains(s, "AAAAhost") || !strings.Contains(s, "AAAAother") {
		t.Errorf("known_hosts = %s", s)
	}
}

func TestHetznerSetupRespectsExistingConfig(t *testing.T) {
	cfgPath := filepath.Join(fakeHetzner(t), "lab.env")
	setup := func() (err error) {
		captureStdout(t, func() { err = run([]string{"--config", cfgPath, "hetzner", "setup", "--server", "7"}) })
		return err
	}
	if err := setup(); err != nil {
		t.Fatal(err)
	}
	// A second run keeps the sizes the user has chosen since.
	if err := core.UpsertEnvValue(cfgPath, "WORKER_COUNT", "3"); err != nil {
		t.Fatal(err)
	}
	if err := setup(); err != nil {
		t.Error(err)
	}
	if cfg, _ := loadRuntimeConfig(cfgPath); cfg.WorkerCount != 3 {
		t.Errorf("worker count was reset to %d", cfg.WorkerCount)
	}
	// The config of another host is left alone.
	if err := core.UpsertEnvValue(cfgPath, "PROXMOX_HOST", "192.0.2.99"); err != nil {
		t.Fatal(err)
	}
	if err := setup(); err == nil {
		t.Error("the config of another host was overwritten")
	}
}

func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	f()
	_ = w.Close()
	return <-done
}
