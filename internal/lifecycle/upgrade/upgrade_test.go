package upgrade

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// buildMinimalConfig constructs a core.Config with only the vmid fields that
// nodeVMID reads, leaving everything else at zero/empty.
func buildMinimalConfig(cpStart, workerStart int) core.Config {
	return core.Config{
		CPVMIDStart:     cpStart,
		WorkerVMIDStart: workerStart,
	}
}

// ── ParseMinor ────────────────────────────────────────────────────────────────

func TestParseMinor(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		// Standard Kubernetes version strings.
		{"v1.29.3", 29},
		{"v1.28.0", 28},
		{"v1.30.1", 30},
		// Without leading "v".
		{"1.29.3", 29},
		{"1.28", 28},
		// Minor-only (as returned by node kubelet info field).
		{"29", 29},
		{"28+", 28},
		// Trailing "+" on full version.
		{"v1.29+", 29},
		// Invalid / empty.
		{"invalid", 0},
		{"", 0},
		{"v", 0},
		{"vX.Y.Z", 0},
		// Very large minor (future-proof).
		{"v1.100.0", 100},
		// Whitespace is stripped.
		{"  v1.31.2  ", 31},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got := ParseMinor(tc.input)
			if got != tc.want {
				t.Errorf("ParseMinor(%q) = %d, want %d", tc.input, got, tc.want)
			}
		})
	}
}

// ── safeSnapName ─────────────────────────────────────────────────────────────

func TestSafeSnapName_MaxLength(t *testing.T) {
	name := safeSnapName("pre-os-upg")
	if len(name) > 40 {
		t.Errorf("safeSnapName length %d > 40: %q", len(name), name)
	}
}

func TestSafeSnapName_ValidChars(t *testing.T) {
	name := safeSnapName("pre-os-upg")
	for i, r := range name {
		valid := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '-' || r == '_'
		if !valid {
			t.Errorf("safeSnapName returned invalid character %q at position %d in %q", r, i, name)
		}
	}
}

func TestSafeSnapName_NonEmpty(t *testing.T) {
	name := safeSnapName("abc")
	if name == "" {
		t.Error("safeSnapName returned empty string")
	}
}

func TestSafeSnapName_LongPrefix(t *testing.T) {
	// A very long prefix should still produce a result ≤ 40 chars.
	longPrefix := strings.Repeat("x", 100)
	name := safeSnapName(longPrefix)
	if len(name) > 40 {
		t.Errorf("safeSnapName with long prefix: length %d > 40", len(name))
	}
}

// ── nodeVMID ─────────────────────────────────────────────────────────────────

func TestNodeVMID(t *testing.T) {
	tests := []struct {
		name      string
		nodeName  string
		cpPrefix  string
		wkrPrefix string
		cpStart   int
		wkrStart  int
		want      int
	}{
		{"first CP", "mycluster-cp1", "mycluster-cp", "mycluster-worker", 100, 200, 100},
		{"second CP", "mycluster-cp2", "mycluster-cp", "mycluster-worker", 100, 200, 101},
		{"third CP", "mycluster-cp3", "mycluster-cp", "mycluster-worker", 100, 200, 102},
		{"first worker", "mycluster-worker1", "mycluster-cp", "mycluster-worker", 100, 200, 200},
		{"second worker", "mycluster-worker2", "mycluster-cp", "mycluster-worker", 100, 200, 201},
		{"unrecognised node", "other-node", "mycluster-cp", "mycluster-worker", 100, 200, 0},
		{"empty node name", "", "mycluster-cp", "mycluster-worker", 100, 200, 0},
		{"node with zero index skipped", "mycluster-cp0", "mycluster-cp", "mycluster-worker", 100, 200, 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := buildMinimalConfig(tc.cpStart, tc.wkrStart)
			got := nodeVMID(tc.nodeName, tc.cpPrefix, tc.wkrPrefix, cfg)
			if got != tc.want {
				t.Errorf("nodeVMID(%q, %q, %q, cfg{cp:%d,wkr:%d}) = %d, want %d",
					tc.nodeName, tc.cpPrefix, tc.wkrPrefix,
					tc.cpStart, tc.wkrStart, got, tc.want)
			}
		})
	}
}
