package hetzner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Right after "pvecm create" corosync has a quorum, but /etc/pve is still
// read-only: writing at once fails with "Permission denied".
func TestScriptsWaitUntilPVEIsWritable(t *testing.T) {
	dir := t.TempDir()
	stub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+body), 0o755); err != nil { //nolint:gosec // must be executable
			t.Fatal(err)
		}
	}
	stub("sleep", `echo x >> "$DIR/slept"`)
	stub("stat", `[ "$(wc -l < "$DIR/slept" 2>/dev/null || echo 0)" -ge "$AFTER" ] && echo lrwxrwxrwx || echo lr-xr-xr-x`)
	run := func(after string) (string, error) {
		_ = os.Remove(filepath.Join(dir, "slept"))
		cmd := exec.Command("bash", "-c", "set -e\n"+script("cfs-ready", nil)+"cfs_ready\necho written")
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "DIR="+dir, "AFTER="+after)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("3"); err != nil || !strings.Contains(out, "written") {
		t.Errorf("writable after a while: %v %s", err, out)
	}
	if out, err := run("1000"); err == nil || strings.Contains(out, "written") {
		t.Errorf("never writable: %v %s", err, out)
	}
	create := script("cluster-create", nil)
	if w, k := strings.LastIndex(create, "\ncfs_ready\n"), strings.Index(create, "authorized_keys"); w < 0 || w > k {
		t.Error("cluster-create writes without waiting")
	}
}
