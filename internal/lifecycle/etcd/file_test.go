package etcd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// one control plane with one snapshot of four bytes
func fakeFiles(t *testing.T, sent string) map[string]string {
	t.Helper()
	got := map[string]string{}
	oldVM, oldDown, oldUp := vm, download, uploadFile
	vm = func(_ core.Config, _, cmd string) (string, error) {
		out := "-rw------- 1 root root 4 1780000000 etcd-snap-1.db\n"
		for name := range got {
			out += "-rw------- 1 root root 4 1780000001 " + name + "\n"
		}
		if strings.Contains(cmd, "etcd.yaml") {
			return "registry.k8s.io/etcd:3.6", nil
		}
		return out, nil
	}
	download = func(_ core.Config, _, _ string, w io.Writer) error { _, err := io.WriteString(w, sent); return err }
	uploadFile = func(_ core.Config, _, cmd string, r io.Reader) error {
		b, err := io.ReadAll(r)
		_, to, _ := strings.Cut(cmd, "tee ")
		got[strings.Trim(filepath.Base(strings.Fields(to)[0]), "'")] = string(b)
		return err
	}
	t.Cleanup(func() { vm, download, uploadFile = oldVM, oldDown, oldUp })
	return got
}

func TestDownloadAndImport(t *testing.T) {
	dir := t.TempDir()
	cfg := core.Config{ClusterName: "k", CPCount: 1, CPIPStart: "10.0.0.1"}
	got := fakeFiles(t, "data")
	if err := Download(cfg, "", dir, func(string) {}); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "k-etcd-snap-1.db")
	if b, err := os.ReadFile(f); err != nil || string(b) != "data" {
		t.Fatal(string(b), err)
	}
	if st, _ := os.Stat(f); st.Mode().Perm() != 0o600 {
		t.Error("others can read the passwords in it")
	}
	if err := Download(cfg, "", dir, func(string) {}); err == nil {
		t.Error("an existing file was replaced")
	}
	name, err := Import(cfg, f, func(string) {})
	if err != nil || name != "k-etcd-snap-1.db" || got[name] != "data" {
		t.Error(name, err, got)
	}
}

func TestDownloadNoticesACutFile(t *testing.T) {
	dir := t.TempDir()
	fakeFiles(t, "da")
	if err := Download(core.Config{CPCount: 1, CPIPStart: "10.0.0.1"}, "", filepath.Join(dir, "x.db"), func(string) {}); err == nil {
		t.Error("half a backup was accepted")
	}
	if l, _ := os.ReadDir(dir); len(l) > 0 {
		t.Error("something was left behind")
	}
}
