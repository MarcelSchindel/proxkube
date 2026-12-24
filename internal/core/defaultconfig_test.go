package core

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCreateConfigFromExample(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "proxkube.env")
	if err := CreateConfigFromExample(p, false); err != nil {
		t.Fatal(err)
	}
	m, err := ParseEnvFile(p)
	if err != nil || len(m) == 0 {
		t.Fatalf("example must parse into settings: %v %v", len(m), err)
	}
	if st, _ := os.Stat(p); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("config must be owner-only, got %v", st.Mode().Perm())
	}
	if err := CreateConfigFromExample(p, false); err == nil {
		t.Error("existing config must not be overwritten without force")
	}
	if err := CreateConfigFromExample(p, true); err != nil {
		t.Errorf("force: %v", err)
	}
}
