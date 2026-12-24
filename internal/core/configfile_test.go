package core

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConfigFilePlainRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.env")
	if err := os.WriteFile(p, []byte("A=1\n# comment\nexport B=\"two\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UpsertEnvValue(p, "A", "9"); err != nil {
		t.Fatal(err)
	}
	if err := UpsertEnvValue(p, "C", "new"); err != nil {
		t.Fatal(err)
	}
	m, err := ParseEnvFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if m["A"] != "9" || m["B"] != "two" || m["C"] != "new" {
		t.Fatalf("got %v", m)
	}
	raw, _ := os.ReadFile(p)
	if IsEncryptedConfig(raw) || !strings.Contains(string(raw), "# comment") {
		t.Fatalf("plain file must stay plain with comments:\n%s", raw)
	}
	if st, _ := os.Stat(p); runtime.GOOS != "windows" && st.Mode().Perm() != 0o644 {
		t.Errorf("existing permissions must be kept, got %v", st.Mode().Perm())
	}
}

func TestIsEncryptedConfig(t *testing.T) {
	for in, want := range map[string]bool{
		EncryptedConfigHeader + "\nAAAA\n":            true,
		"\ufeff" + EncryptedConfigHeader + "\nAAAA\n": true,
		"# normal comment\nA=1\n":                     false,
		"":                                            false,
	} {
		if got := IsEncryptedConfig([]byte(in)); got != want {
			t.Errorf("IsEncryptedConfig(%q) = %v", in, got)
		}
	}
}

func TestEncryptedConfigOnNonWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("DPAPI available")
	}
	p := filepath.Join(t.TempDir(), "c.env")
	os.WriteFile(p, []byte(EncryptedConfigHeader+"\nAQID\n"), 0o600)
	if _, err := ParseEnvFile(p); !errors.Is(err, ErrEncryptedConfigUnsupported) {
		t.Fatalf("want ErrEncryptedConfigUnsupported, got %v", err)
	}
}
