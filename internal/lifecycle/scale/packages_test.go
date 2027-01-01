package scale

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runPackages runs the script with programs that only write down how they were
// called, on a machine that looks as described.
func runPackages(t *testing.T, osRelease, arch, cgroups, config string, have ...string) (calls, out string, err error) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, text string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	log := filepath.Join(dir, "log")
	note := "#!/bin/bash\necho \"$(basename $0) $*\" >> " + log + "\n"
	for _, c := range append([]string{"apt-get", "apt-mark", "curl", "gpg", "cp", "chmod", "mkdir"}, have...) {
		body := note
		switch c {
		case "kubeadm":
			body += "echo v1.35.2\n"
		case "containerd":
			body += "echo 'SystemdCgroup = false'\n"
		}
		write("bin/"+c, body, 0o755)
	}
	write("bin/sudo", "#!/bin/bash\n[ \"$1\" = -E ] && shift\nexec \"$@\"\n", 0o755)
	write("bin/dpkg", "#!/bin/bash\necho "+arch+"\n", 0o755)
	write("bin/tee", note+"while read -r l; do echo \"  > $l\" >> "+log+"; done\n", 0o755)
	s := strings.NewReplacer("/etc/os-release", write("os-release", osRelease, 0o644), "/sys/fs/cgroup/cgroup.controllers", write("cgroups", cgroups, 0o644),
		"/etc/containerd/config.toml", write("config.toml", config, 0o644)).Replace(packagesScript("v1.36.1"))
	cmd := exec.Command("bash", "-c", "set -euo pipefail\n"+s)
	cmd.Env = []string{"PATH=" + filepath.Join(dir, "bin")} // nothing of this computer
	for _, c := range []string{"bash", "basename", "grep", "sed"} {
		tool, err := exec.LookPath(c)
		if err != nil {
			t.Skip(c, "is missing")
		}
		if err := os.Symlink(tool, filepath.Join(dir, "bin", c)); err != nil {
			t.Fatal(err)
		}
	}
	b, err := cmd.CombinedOutput()
	l, _ := os.ReadFile(log)
	return string(l), string(b), err
}

func TestPackages(t *testing.T) {
	const pi = "ID=debian\nVERSION_CODENAME=trixie\n"
	calls, out, err := runPackages(t, pi, "arm64", "cpu memory pids", "")
	if err != nil {
		// containerd is not there after the pretended installation, everything before must be right
		if !strings.Contains(out, "containerd") {
			t.Fatal(err, out)
		}
	}
	if !strings.Contains(calls, "arch=arm64") || !strings.Contains(calls, "linux/debian trixie stable") {
		t.Errorf("wrong package source:\n%s", calls)
	}

	// Docker is installed: its containerd stays, the interface for Kubernetes is switched on
	calls, out, err = runPackages(t, "ID=ubuntu\nVERSION_CODENAME=noble\n", "amd64", "cpu memory", "disabled_plugins = [\"cri\"]\n", "containerd", "kubelet", "kubeadm")
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains(calls, "containerd.io") || !strings.Contains(calls, "SystemdCgroup = true") {
		t.Errorf("containerd:\n%s", calls)
	}
	// the template had 1.35, the cluster runs 1.36.1
	if !strings.Contains(calls, "kubeadm=1.36.1-*") || !strings.Contains(calls, "stable:/v1.36/deb") {
		t.Errorf("the version of the cluster is not installed:\n%s", calls)
	}

	if _, out, err := runPackages(t, pi, "arm64", "cpu pids", "", "containerd"); err == nil || !strings.Contains(out, "cmdline.txt") {
		t.Error("a Pi without memory limits was accepted:", out)
	}
	if _, out, err := runPackages(t, pi, "armhf", "memory", "", "containerd"); err == nil || !strings.Contains(out, "64-bit") {
		t.Error("a 32-bit system was accepted:", out)
	}
}
