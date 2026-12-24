package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseEnvFile(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "k8s.env")
	content := `# header comment
CLUSTER_NAME=homelab
export PROXMOX_HOST=10.0.0.1
QUOTED="hello world"
SINGLE='single'
TRAILING=value # inline comment
EMPTY=

# blank line above
WITH_EQ=a=b=c
`
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := parseEnvFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"CLUSTER_NAME": "homelab",
		"PROXMOX_HOST": "10.0.0.1",
		"QUOTED":       "hello world",
		"SINGLE":       "single",
		"TRAILING":     "value",
		"EMPTY":        "",
		"WITH_EQ":      "a=b=c",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("key %q: got %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("unexpected keys: %v", got)
	}
}

func TestParseEnvFileMissing(t *testing.T) {
	if _, err := parseEnvFile("/does/not/exist.env"); err == nil {
		t.Error("expected error for missing file")
	}
}

func TestIntWithDefault(t *testing.T) {
	cases := []struct {
		in   string
		def  int
		want int
	}{
		{"", 42, 42},
		{"7", 42, 7},
		{"  7  ", 42, 7},
		{"not-a-number", 42, 42},
		{"0", 42, 0},
		{"-3", 42, -3},
	}
	for _, tc := range cases {
		if got := intWithDefault(tc.in, tc.def); got != tc.want {
			t.Errorf("intWithDefault(%q, %d) = %d, want %d", tc.in, tc.def, got, tc.want)
		}
	}
}

func TestExpandHome(t *testing.T) {
	t.Setenv("HOME", "/tmp/fakehome")
	cases := []struct {
		in, want string
	}{
		{"~/foo", "/tmp/fakehome/foo"},
		{"~", "/tmp/fakehome"},
		{"$HOME/bar", "/tmp/fakehome/bar"},
		{"/abs/path", "/abs/path"},
		{"relative/path", "relative/path"},
	}
	for _, tc := range cases {
		if got := expandHome(tc.in); got != tc.want {
			t.Errorf("expandHome(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIncrementIPv4(t *testing.T) {
	cases := []struct {
		ip   string
		n    int
		want string
	}{
		{"10.0.0.1", 1, "10.0.0.2"},
		{"10.0.0.254", 2, "10.0.1.0"},
		{"192.168.1.10", 10, "192.168.1.20"},
		{"not-an-ip", 1, "not-an-ip"}, // invalid input returned unchanged
	}
	for _, tc := range cases {
		if got := incrementIPv4(tc.ip, tc.n); got != tc.want {
			t.Errorf("incrementIPv4(%q, %d) = %q, want %q", tc.ip, tc.n, got, tc.want)
		}
	}
}

func TestLoadRuntimeConfigDefaults(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "k8s.env")
	content := "CLUSTER_NAME=unit-test\nPROXMOX_HOST=10.0.0.1\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadRuntimeConfig(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClusterName != "unit-test" {
		t.Errorf("ClusterName: got %q, want unit-test", cfg.ClusterName)
	}
	if cfg.ProxmoxHost != "10.0.0.1" {
		t.Errorf("ProxmoxHost: got %q, want 10.0.0.1", cfg.ProxmoxHost)
	}
	if cfg.CNIPlugin != "flannel" {
		t.Errorf("CNIPlugin default: got %q, want flannel", cfg.CNIPlugin)
	}
	if cfg.CPCount != 1 {
		t.Errorf("CPCount default: got %d, want 1", cfg.CPCount)
	}
}

func TestLoadRuntimeConfigRequiresProxmoxHost(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "k8s.env")
	if err := os.WriteFile(envPath, []byte("CLUSTER_NAME=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRuntimeConfig(envPath); err == nil {
		t.Error("expected error when PROXMOX_HOST missing")
	}
}
