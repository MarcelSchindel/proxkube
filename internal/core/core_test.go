package core

import (
	"os"
	"path/filepath"
	"testing"
)

// ─── ParseEnvFile ─────────────────────────────────────────────────────────────

func TestParseEnvFile_ValidFile(t *testing.T) {
	content := `
# this is a comment
CLUSTER_NAME=mycluster
PROXMOX_HOST=10.0.0.1
EXPORT_ME=yes
export EXPORTED_KEY=exported_value
CP_COUNT=3
`
	path := writeTempFile(t, content)
	m, err := ParseEnvFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cases := map[string]string{
		"CLUSTER_NAME": "mycluster",
		"PROXMOX_HOST": "10.0.0.1",
		"EXPORT_ME":    "yes",
		"EXPORTED_KEY": "exported_value",
		"CP_COUNT":     "3",
	}
	for k, want := range cases {
		if got := m[k]; got != want {
			t.Errorf("ParseEnvFile[%q] = %q, want %q", k, got, want)
		}
	}
}

func TestParseEnvFile_Comments(t *testing.T) {
	content := "# full line comment\nKEY=value # inline comment\nKEY2=value2  # another\n"
	path := writeTempFile(t, content)
	m, err := ParseEnvFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := m["KEY"]; got != "value" {
		t.Errorf("inline comment not stripped: %q", got)
	}
	if got := m["KEY2"]; got != "value2" {
		t.Errorf("inline comment not stripped: %q", got)
	}
	if _, ok := m["# full line comment"]; ok {
		t.Error("comment line should not appear as key")
	}
}

func TestParseEnvFile_QuotedValues(t *testing.T) {
	content := `DOUBLE="double quoted"
SINGLE='single quoted'
UNQUOTED=plain
`
	path := writeTempFile(t, content)
	m, err := ParseEnvFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := m["DOUBLE"]; got != "double quoted" {
		t.Errorf("double quotes not stripped: %q", got)
	}
	if got := m["SINGLE"]; got != "single quoted" {
		t.Errorf("single quotes not stripped: %q", got)
	}
	if got := m["UNQUOTED"]; got != "plain" {
		t.Errorf("unquoted value wrong: %q", got)
	}
}

func TestParseEnvFile_EmptyFile(t *testing.T) {
	path := writeTempFile(t, "")
	m, err := ParseEnvFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(m) != 0 {
		t.Errorf("expected empty map, got %v", m)
	}
}

func TestParseEnvFile_MissingFile(t *testing.T) {
	_, err := ParseEnvFile("/tmp/this-file-does-not-exist-proxkube-test.env")
	if err == nil {
		t.Error("expected error for missing file, got nil")
	}
}

func TestParseEnvFile_MalformedLines(t *testing.T) {
	// Lines without '=' or with empty key should be silently skipped.
	content := "NOEQUALS\n=NOKEY\nGOOD=value\n"
	path := writeTempFile(t, content)
	m, err := ParseEnvFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := m["GOOD"]; got != "value" {
		t.Errorf("GOOD = %q, want %q", got, "value")
	}
	if _, ok := m["NOEQUALS"]; ok {
		t.Error("malformed line without '=' should not appear as key")
	}
	if _, ok := m[""]; ok {
		t.Error("empty key should not appear")
	}
}

func TestParseEnvFile_OnlyComments(t *testing.T) {
	content := "# comment1\n# comment2\n"
	path := writeTempFile(t, content)
	m, err := ParseEnvFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(m) != 0 {
		t.Errorf("expected empty map for comment-only file, got %v", m)
	}
}

// ─── IntDefault ───────────────────────────────────────────────────────────────

func TestIntDefault(t *testing.T) {
	cases := []struct {
		s    string
		def  int
		want int
	}{
		{"42", 0, 42},
		{"0", 5, 0},
		{"-3", 10, -3},
		{"  7  ", 0, 7}, // trimmed whitespace
		{"", 99, 99},
		{"notanint", 99, 99},
		{"3.14", 0, 0},
		{"9999999999999999999", 1, 1}, // overflow
	}
	for _, c := range cases {
		if got := IntDefault(c.s, c.def); got != c.want {
			t.Errorf("IntDefault(%q, %d) = %d, want %d", c.s, c.def, got, c.want)
		}
	}
}

// ─── ExpandHome ───────────────────────────────────────────────────────────────

func TestExpandHome(t *testing.T) {
	home := os.Getenv("HOME")
	if home == "" {
		t.Skip("HOME not set")
	}
	cases := []struct {
		in, want string
	}{
		{"~/foo/bar", home + "/foo/bar"},
		{"~", home},
		{"/absolute/path", "/absolute/path"},
		{"relative/path", "relative/path"},
		{"", ""},
		{"$HOME/.kube/config", home + "/.kube/config"},
		{"/no/tilde/here", "/no/tilde/here"},
		{"~noSlash", "~noSlash"}, // tilde not followed by / — not a home path
	}
	for _, c := range cases {
		if got := ExpandHome(c.in); got != c.want {
			t.Errorf("ExpandHome(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestExpandHome_NoHomeEnv(t *testing.T) {
	original := os.Getenv("HOME")
	t.Cleanup(func() { os.Setenv("HOME", original) })
	os.Setenv("HOME", "")

	// When HOME is empty, path is returned unchanged.
	path := "~/somepath"
	if got := ExpandHome(path); got != path {
		t.Errorf("ExpandHome with empty HOME: got %q, want %q", got, path)
	}
}

// ─── AutoDetect ───────────────────────────────────────────────────────────────

func TestAutoDetect_NoConfigFound(t *testing.T) {
	// Point HOME and cwd to empty temp dirs so AutoDetect finds nothing.
	emptyDir := t.TempDir()

	origHome := os.Getenv("HOME")
	origDir, _ := os.Getwd()
	t.Cleanup(func() {
		os.Setenv("HOME", origHome)
		os.Chdir(origDir)
	})

	os.Setenv("HOME", emptyDir)
	os.Chdir(emptyDir)

	path, err := AutoDetect()
	if err != nil {
		t.Fatalf("AutoDetect returned unexpected error: %v", err)
	}
	if path != "" {
		t.Errorf("AutoDetect returned %q, want empty when no config found", path)
	}
}

func TestAutoDetect_WellKnownLocation(t *testing.T) {
	tmpHome := t.TempDir()

	origHome := os.Getenv("HOME")
	t.Cleanup(func() { os.Setenv("HOME", origHome) })
	os.Setenv("HOME", tmpHome)

	// Create the well-known path.
	cfgDir := filepath.Join(tmpHome, ".config", "proxkube")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "proxkube.env")
	if err := os.WriteFile(cfgPath, []byte("PROXMOX_HOST=pve\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	got, err := AutoDetect()
	if err != nil {
		t.Fatalf("AutoDetect error: %v", err)
	}
	if got != cfgPath {
		t.Errorf("AutoDetect = %q, want %q", got, cfgPath)
	}
}

func TestAutoDetect_CWDSingleEnvFile(t *testing.T) {
	tmpDir := t.TempDir()
	tmpHome := t.TempDir() // empty HOME so well-known paths don't match

	origHome := os.Getenv("HOME")
	origDir, _ := os.Getwd()
	t.Cleanup(func() {
		os.Setenv("HOME", origHome)
		os.Chdir(origDir)
	})
	os.Setenv("HOME", tmpHome)
	os.Chdir(tmpDir)

	envFile := filepath.Join(tmpDir, "mytest.env")
	if err := os.WriteFile(envFile, []byte("PROXMOX_HOST=pve\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	got, err := AutoDetect()
	if err != nil {
		t.Fatalf("AutoDetect error: %v", err)
	}
	if got != envFile {
		t.Errorf("AutoDetect = %q, want %q", got, envFile)
	}
}

// ─── Load ─────────────────────────────────────────────────────────────────────

func TestLoad_FieldsPopulated(t *testing.T) {
	content := `PROXMOX_HOST=192.168.1.10
CLUSTER_NAME=testcluster
CP_COUNT=3
WORKER_COUNT=5
LB_ENABLED=true
PROXMOX_API_INSECURE_TLS=true
CNI_PLUGIN=calico
PROXMOX_NODES=pve1,pve2
`
	path := writeTempFile(t, content)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.ClusterName != "testcluster" {
		t.Errorf("ClusterName = %q, want %q", cfg.ClusterName, "testcluster")
	}
	if cfg.ProxmoxHost != "192.168.1.10" {
		t.Errorf("ProxmoxHost = %q, want %q", cfg.ProxmoxHost, "192.168.1.10")
	}
	if cfg.CPCount != 3 {
		t.Errorf("CPCount = %d, want 3", cfg.CPCount)
	}
	if cfg.WorkerCount != 5 {
		t.Errorf("WorkerCount = %d, want 5", cfg.WorkerCount)
	}
	if !cfg.LBEnabled {
		t.Error("LBEnabled should be true")
	}
	if !cfg.ProxmoxInsecureTLS {
		t.Error("ProxmoxInsecureTLS should be true")
	}
	if cfg.CNIPlugin != "calico" {
		t.Errorf("CNIPlugin = %q, want %q", cfg.CNIPlugin, "calico")
	}
	if cfg.ProxmoxNodes != "pve1,pve2" {
		t.Errorf("ProxmoxNodes = %q, want %q", cfg.ProxmoxNodes, "pve1,pve2")
	}
}

func TestLoad_Defaults(t *testing.T) {
	// Only PROXMOX_HOST is required; everything else should be default.
	content := "PROXMOX_HOST=pve.local\n"
	path := writeTempFile(t, content)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.ClusterName != "k8s" {
		t.Errorf("default ClusterName = %q, want %q", cfg.ClusterName, "k8s")
	}
	if cfg.CPCount != 1 {
		t.Errorf("default CPCount = %d, want 1", cfg.CPCount)
	}
	if cfg.WorkerCount != 2 {
		t.Errorf("default WorkerCount = %d, want 2", cfg.WorkerCount)
	}
	if cfg.CNIPlugin != "flannel" {
		t.Errorf("default CNIPlugin = %q, want %q", cfg.CNIPlugin, "flannel")
	}
	// APIUrl should be auto-derived.
	if cfg.ProxmoxAPIURL != "https://pve.local:8006" {
		t.Errorf("ProxmoxAPIURL = %q, want %q", cfg.ProxmoxAPIURL, "https://pve.local:8006")
	}
}

func TestLoad_MissingProxmoxHost(t *testing.T) {
	content := "CLUSTER_NAME=noproxmox\n"
	path := writeTempFile(t, content)
	_, err := Load(path)
	if err == nil {
		t.Error("expected error when PROXMOX_HOST is missing, got nil")
	}
}

func TestLoad_MissingFile(t *testing.T) {
	_, err := Load("/tmp/nonexistent-proxkube-test-load.env")
	if err == nil {
		t.Error("expected error for missing config file, got nil")
	}
}

func TestLoad_APIURLNotOverriddenWhenSet(t *testing.T) {
	content := "PROXMOX_HOST=pve\nPROXMOX_API_URL=https://custom.api:9999\n"
	path := writeTempFile(t, content)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.ProxmoxAPIURL != "https://custom.api:9999" {
		t.Errorf("ProxmoxAPIURL = %q, want %q", cfg.ProxmoxAPIURL, "https://custom.api:9999")
	}
}

func TestLoad_ExpandHomeInPaths(t *testing.T) {
	home := os.Getenv("HOME")
	if home == "" {
		t.Skip("HOME not set")
	}
	content := "PROXMOX_HOST=pve\nLOG_DIR=~/my-logs\nKUBECONFIG_LOCAL=~/kube.conf\n"
	path := writeTempFile(t, content)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.LogDir != home+"/my-logs" {
		t.Errorf("LogDir = %q, want %q", cfg.LogDir, home+"/my-logs")
	}
	if cfg.KubeconfigPath != home+"/kube.conf" {
		t.Errorf("KubeconfigPath = %q, want %q", cfg.KubeconfigPath, home+"/kube.conf")
	}
}

func TestLoad_EmptyConfigPath_NoFileFound(t *testing.T) {
	// With an empty HOME dir and empty cwd, Load("") should fail.
	emptyDir := t.TempDir()
	origHome := os.Getenv("HOME")
	origDir, _ := os.Getwd()
	t.Cleanup(func() {
		os.Setenv("HOME", origHome)
		os.Chdir(origDir)
	})
	os.Setenv("HOME", emptyDir)
	os.Chdir(emptyDir)

	_, err := Load("")
	if err == nil {
		t.Error("expected error when no config found and path is empty, got nil")
	}
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func writeTempFile(t *testing.T, content string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "proxkube-test-*.env")
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close temp file: %v", err)
	}
	return f.Name()
}
