package main

import (
	"strings"
	"testing"
)

// ── parseDiskSizeBytes ────────────────────────────────────────────────────────

// ── isProxmoxLockError ────────────────────────────────────────────────────────

// ── buildVMCloudInitParams ────────────────────────────────────────────────────

// ── vm name helpers ───────────────────────────────────────────────────────────

// ── buildHAProxyConfig ────────────────────────────────────────────────────────

// ── buildKeepalivedConfig ─────────────────────────────────────────────────────

func TestBuildKeepalivedConfig(t *testing.T) {
	got := buildKeepalivedConfig("test", "192.168.1.100", true, "", nil)
	for _, want := range []string{"192.168.1.100", "vrrp_instance VI_1", "state MASTER", "priority 110", "interface eth0", "chk_haproxy"} {
		if !strings.Contains(got, want) {
			t.Errorf("keepalived config missing %q", want)
		}
	}
	if strings.Contains(got, "unicast_peer") {
		t.Error("single LB must not have unicast peers")
	}
	backup := buildKeepalivedConfig("test", "192.168.1.100", false, "ens18", []string{"192.168.1.199"})
	for _, want := range []string{"state BACKUP", "priority 100", "interface ens18", "unicast_peer", "192.168.1.199"} {
		if !strings.Contains(backup, want) {
			t.Errorf("backup keepalived config missing %q", want)
		}
	}
}

// ── fmtBytes ─────────────────────────────────────────────────────────────────

func TestFmtBytes(t *testing.T) {
	cases := []struct {
		in   uint64
		want string
	}{
		{0, "0B"},
		{512, "512B"},
		{1023, "1023B"},
		{1024, "1.0K"},
		{1536, "1.5K"},
		{1024 * 1024, "1.0M"},
		{512 * 1024 * 1024, "512.0M"},
		{1024 * 1024 * 1024, "1.0G"},
		{2*1024*1024*1024 + 512*1024*1024, "2.5G"},
	}
	for _, c := range cases {
		if got := fmtBytes(c.in); got != c.want {
			t.Errorf("fmtBytes(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

// ── splitNonEmptyLines / tailNonEmptyLines ────────────────────────────────────

func TestSplitNonEmptyLines(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"a\nb\nc", []string{"a", "b", "c"}},
		{"\na\n\nb\n", []string{"a", "b"}},
		{"  \n  \n", nil},
		{"a", []string{"a"}},
	}
	for _, c := range cases {
		got := splitNonEmptyLines(c.in)
		if len(got) != len(c.want) {
			t.Errorf("splitNonEmptyLines(%q) = %v, want %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("splitNonEmptyLines(%q)[%d] = %q, want %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}

// ── parseCSV / parseKeyValueCSV ───────────────────────────────────────────────

// ── shellEscape ───────────────────────────────────────────────────────────────

func TestShellEscape(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"hello", "'hello'"},
		{"hello world", "'hello world'"},
		{"it's", "'it'\\''s'"},
		{"", "''"},
	}
	for _, c := range cases {
		if got := shellEscape(c.in); got != c.want {
			t.Errorf("shellEscape(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// ── collectIPsCSV ─────────────────────────────────────────────────────────────

// ── minDaysInCheckExpiration ──────────────────────────────────────────────────
