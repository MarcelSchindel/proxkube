package transfer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

const pw = "correct horse"

// The file in testdata was written by the code of proxkube Desktop.
func TestImportFromDesktop(t *testing.T) {
	root := t.TempDir()
	dir, def := filepath.Join(root, "proxkube"), filepath.Join(root, "proxkube", "cluster.env")
	if _, err := Import("testdata/desktop.pkbackup", "wrong password", dir, def); !errors.Is(err, ErrPassword) {
		t.Fatal("wrong password:", err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("something was written with a wrong password")
	}
	r, err := Import("testdata/desktop.pkbackup", pw, dir, def)
	if err != nil {
		t.Fatal(err)
	}
	if r.Active != def || len(r.Configs) != 2 || r.Values != 1 {
		t.Errorf("%+v", r)
	}
	env, err := core.ParseEnvFile(def)
	if err != nil || env["CLUSTER_NAME"] != "homelab" || env["PROXMOX_SSH_KEY"] != r.Key {
		t.Errorf("%v %v", env, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "cluster.addon-values", "traefik.yaml")); string(b) != "a: 1\n" {
		t.Errorf("values: %q", b)
	}
	if st, err := os.Stat(r.Key); err != nil || st.Mode().Perm() != 0o600 {
		t.Error("ssh key:", err)
	}
	if _, err := os.Stat(filepath.Join(root, "evil.env")); err == nil {
		t.Error("a file was written outside the folder")
	}
}

func TestRoundTrip(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	kube := filepath.Join(b, "kube", "config")
	src, key := filepath.Join(a, "k.env"), filepath.Join(a, "key")
	for p, s := range map[string]string{src: "CLUSTER_NAME=k\nPROXMOX_SSH_KEY=" + key + "\nKUBECONFIG_LOCAL=" + kube + "\n", key: "KEY", key + ".pub": "PUB"} {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.MkdirAll(filepath.Dir(kube), 0o700), os.WriteFile(kube, []byte("KUBE"), 0o600)); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(a, "x.pkbackup")
	if _, err := Export(a, src, to, "short"); err == nil {
		t.Error("a short password was accepted")
	}
	if n, err := Export(a, src, to, pw); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err := Export(a, src, to, pw); err == nil {
		t.Error("an existing file was replaced")
	}
	if raw, _ := os.ReadFile(to); bytes.Contains(raw, []byte("KEY")) || bytes.Contains(raw, []byte("CLUSTER")) {
		t.Error("the file is readable")
	}
	if err := errors.Join(os.Remove(kube), os.Remove(key)); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(b, "proxkube")
	r, err := Import(to, pw, dir, filepath.Join(dir, "cluster.env"))
	if err != nil || len(r.Kube) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if got, _ := os.ReadFile(kube); string(got) != "KUBE" {
		t.Errorf("kubeconfig %q", got)
	}
	if got, _ := os.ReadFile(r.Key); string(got) != "KEY" {
		t.Errorf("key %q", got)
	}
}
