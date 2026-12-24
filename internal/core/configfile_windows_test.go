//go:build windows

package core

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDPAPIConfigRoundTrip(t *testing.T) {
	blob, err := dpapiProtect([]byte("PROXMOX_HOST=10.0.0.2\nPROXMOX_TOKEN_SECRET=geheim\n"))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "c.env")
	os.WriteFile(p, []byte(EncryptedConfigHeader+"\n"+base64.StdEncoding.EncodeToString(blob)+"\n"), 0o600)

	m, err := ParseEnvFile(p)
	if err != nil || m["PROXMOX_TOKEN_SECRET"] != "geheim" {
		t.Fatalf("decrypt: %v %v", m, err)
	}
	if err := UpsertEnvValue(p, "ADDON_HARBOR", "true"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if !IsEncryptedConfig(raw) || strings.Contains(string(raw), "geheim") || strings.Contains(string(raw), "ADDON_HARBOR") {
		t.Fatalf("file must stay encrypted:\n%s", raw)
	}
	m, err = ParseEnvFile(p)
	if err != nil || m["ADDON_HARBOR"] != "true" || m["PROXMOX_HOST"] != "10.0.0.2" {
		t.Fatalf("after upsert: %v %v", m, err)
	}
}

// A file encrypted by proxkube Desktop (.NET ProtectedData, CurrentUser) must be
// readable by the engine. CI writes it with PowerShell and points this test at it.
func TestDPAPIConfigFromDotNet(t *testing.T) {
	p := os.Getenv("PROXKUBE_DPAPI_FIXTURE")
	if p == "" {
		t.Skip("PROXKUBE_DPAPI_FIXTURE not set")
	}
	m, err := ParseEnvFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if m["PROXKUBE_FIXTURE"] != "ok-äöü" {
		t.Fatalf("got %v", m)
	}
}
