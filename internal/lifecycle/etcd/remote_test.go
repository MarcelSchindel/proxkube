package etcd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The node runs Linux, whatever this computer runs. Building its paths with
// path/filepath breaks every snapshot command on Windows.
func TestNoLocalPathsForTheNode(t *testing.T) {
	src, err := os.ReadFile("etcd.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "filepath.") && strings.Contains(string(src), "path/filepath") {
		t.Error("etcd.go uses path/filepath for paths on the node")
	}
	if p := remotePath("/var/lib/etcd-backups", "a.db"); p != "/var/lib/etcd-backups/a.db" {
		t.Errorf("path = %s", p)
	}
}

func TestStraySnapshotsAreRescued(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("needs bash")
	}
	home, dir := t.TempDir(), filepath.Join(t.TempDir(), "backups")
	for _, f := range []string{"varlibetcd-backupsetcd-snap-20261225-150405.db", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(home, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // nothing left the second time
		cmd := exec.Command("bash", "-c", `sudo() { "$@"; }; `+rescueStrays(dir)+"true")
		cmd.Env = append(os.Environ(), "HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "etcd-snap-20261225-150405.db")); err != nil {
		t.Error("the snapshot was not moved")
	}
	if _, err := os.Stat(filepath.Join(home, "notes.txt")); err != nil {
		t.Error("another file was touched")
	}
}
