package list

import (
	"os"
	"path/filepath"
	"testing"
)

// ── ContainsPrefix ────────────────────────────────────────────────────────────

func TestContainsPrefix(t *testing.T) {
	tests := []struct {
		name   string
		lines  []string
		prefix string
		want   bool
	}{
		{
			name:   "matching prefix in first element",
			lines:  []string{"kubernetes_version: v1.29.3", "cp_ips: [10.0.0.1]"},
			prefix: "kubernetes_version:",
			want:   true,
		},
		{
			name:   "matching prefix in last element",
			lines:  []string{"kubernetes_version: v1.29.3", "cp_ips: [10.0.0.1]"},
			prefix: "cp_ips:",
			want:   true,
		},
		{
			name:   "non-matching prefix",
			lines:  []string{"kubernetes_version: v1.29.3", "cp_ips: [10.0.0.1]"},
			prefix: "worker_ips:",
			want:   false,
		},
		{
			name:   "empty slice returns false",
			lines:  []string{},
			prefix: "kubernetes_version:",
			want:   false,
		},
		{
			name:   "nil slice returns false",
			lines:  nil,
			prefix: "kubernetes_version:",
			want:   false,
		},
		{
			name:   "empty prefix matches every element",
			lines:  []string{"anything"},
			prefix: "",
			want:   true,
		},
		{
			name:   "empty prefix on empty slice returns false",
			lines:  []string{},
			prefix: "",
			want:   false,
		},
		{
			name:   "prefix longer than any element",
			lines:  []string{"short"},
			prefix: "short_but_longer_than_value",
			want:   false,
		},
		{
			name:   "exact full-string match is also a prefix match",
			lines:  []string{"exact"},
			prefix: "exact",
			want:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ContainsPrefix(tc.lines, tc.prefix)
			if got != tc.want {
				t.Errorf("ContainsPrefix(%v, %q) = %v, want %v", tc.lines, tc.prefix, got, tc.want)
			}
		})
	}
}

// ── ExtractInventorySummary ───────────────────────────────────────────────────

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "inventory.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("setup: write temp file: %v", err)
	}
	return path
}

func TestExtractInventorySummary_MissingFile(t *testing.T) {
	_, err := ExtractInventorySummary("/nonexistent/path/inventory.yaml")
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
}

func TestExtractInventorySummary_EmptyFile(t *testing.T) {
	path := writeTemp(t, "")
	lines, err := ExtractInventorySummary(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 0 {
		t.Errorf("expected empty result for empty file, got %v", lines)
	}
}

func TestExtractInventorySummary_KubernetesVersion(t *testing.T) {
	content := "kubernetes_version: v1.29.3\n"
	path := writeTemp(t, content)
	lines, err := ExtractInventorySummary(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ContainsPrefix(lines, "kubernetes_version:") {
		t.Errorf("expected kubernetes_version line in %v", lines)
	}
}

func TestExtractInventorySummary_ExplicitCPIPsLine(t *testing.T) {
	// When the file already contains a cp_ips: field, it should be passed through.
	content := "kubernetes_version: v1.29.3\ncp_ips: [10.0.0.1]\n"
	path := writeTemp(t, content)
	lines, err := ExtractInventorySummary(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ContainsPrefix(lines, "cp_ips:") {
		t.Errorf("expected cp_ips line in %v", lines)
	}
}

func TestExtractInventorySummary_CPIPsFromSection(t *testing.T) {
	// When cp_ips is not explicit, IPs from control_planes section are collected.
	content := `kubernetes_version: v1.29.3
control_planes:
  - name: cp1
    ip: 10.0.0.1
  - name: cp2
    ip: 10.0.0.2

workers:
  - name: w1
    ip: 10.0.1.1
`
	path := writeTemp(t, content)
	lines, err := ExtractInventorySummary(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ContainsPrefix(lines, "cp_ips:") {
		t.Errorf("expected synthesised cp_ips line in %v", lines)
	}
	if !ContainsPrefix(lines, "worker_ips:") {
		t.Errorf("expected synthesised worker_ips line in %v", lines)
	}
	if !ContainsPrefix(lines, "kubernetes_version:") {
		t.Errorf("expected kubernetes_version line in %v", lines)
	}
}

func TestExtractInventorySummary_NoSections(t *testing.T) {
	// File with only unrelated lines: nothing interesting should appear.
	content := "cluster_name: mycluster\nsome_other_key: value\n"
	path := writeTemp(t, content)
	lines, err := ExtractInventorySummary(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, l := range lines {
		t.Errorf("expected no output lines, got %q", l)
	}
}

func TestExtractInventorySummary_WorkerIPsFromSection(t *testing.T) {
	content := `workers:
  - name: w1
    ip: 192.168.1.10
  - name: w2
    ip: 192.168.1.11
`
	path := writeTemp(t, content)
	lines, err := ExtractInventorySummary(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ContainsPrefix(lines, "worker_ips:") {
		t.Errorf("expected worker_ips line in %v", lines)
	}
	// No CP section — cp_ips should NOT appear.
	if ContainsPrefix(lines, "cp_ips:") {
		t.Errorf("did not expect cp_ips line when section is absent, got %v", lines)
	}
}

func TestExtractInventorySummary_ExistingWorkerIPsLineNotDuplicated(t *testing.T) {
	// If worker_ips is already explicit it must not be synthesised again.
	content := "worker_ips: [10.0.1.1]\nworkers:\n  - name: w1\n    ip: 10.0.1.1\n"
	path := writeTemp(t, content)
	lines, err := ExtractInventorySummary(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	count := 0
	for _, l := range lines {
		if len(l) >= len("worker_ips:") && l[:len("worker_ips:")] == "worker_ips:" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected exactly 1 worker_ips line, got %d in %v", count, lines)
	}
}
