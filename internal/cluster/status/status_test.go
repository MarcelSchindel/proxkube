package status

import (
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// ── ParseTrailingInt ──────────────────────────────────────────────────────────

func TestParseTrailingInt(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  int
	}{
		{"cp-1", "cp-1", 1},
		{"worker-42", "worker-42", 42},
		{"worker-0", "worker-0", 0},
		{"no number", "no-number", 0},
		{"empty string", "", 0},
		{"only digits", "123", 123},
		{"mixed prefix and digits", "abc123", 123},
		{"large number", "worker-1234567", 1234567},
		{"single digit", "n3", 3},
		{"all letters", "abcdef", 0},
		{"trailing dash no digit", "worker-", 0},
		{"mycluster-cp-2", "mycluster-cp-2", 2},
		{"mycluster-worker-10", "mycluster-worker-10", 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseTrailingInt(tc.input)
			if got != tc.want {
				t.Errorf("ParseTrailingInt(%q) = %d, want %d", tc.input, got, tc.want)
			}
		})
	}
}

// ── ClassifyProxmoxVMs ────────────────────────────────────────────────────────

func TestClassifyProxmoxVMs_Ordering(t *testing.T) {
	cfg := core.Config{
		ClusterName: "mycluster",
		LBEnabled:   true,
	}

	vms := []proxmox.VMStatus{
		{VMID: 203, Name: "mycluster-worker-3", Status: "running"},
		{VMID: 201, Name: "mycluster-worker-1", Status: "running"},
		{VMID: 101, Name: "mycluster-cp-1", Status: "running"},
		{VMID: 100, Name: "mycluster-lb", Status: "running"},
		{VMID: 202, Name: "mycluster-worker-2", Status: "running"},
		{VMID: 102, Name: "mycluster-cp-2", Status: "running"},
		{VMID: 999, Name: "unrelated-vm", Status: "running"},
	}

	hits := ClassifyProxmoxVMs(cfg, vms)

	// LB first (kind=0), then CPs (kind=1), then workers (kind=2)
	// Unrelated VM must be excluded.
	wantNames := []string{
		"mycluster-lb",
		"mycluster-cp-1",
		"mycluster-cp-2",
		"mycluster-worker-1",
		"mycluster-worker-2",
		"mycluster-worker-3",
	}
	if len(hits) != len(wantNames) {
		t.Fatalf("ClassifyProxmoxVMs: len=%d, want %d. hits=%v", len(hits), len(wantNames), hits)
	}
	for i, h := range hits {
		if h.Name != wantNames[i] {
			t.Errorf("hits[%d].Name = %q, want %q", i, h.Name, wantNames[i])
		}
	}
}

func TestClassifyProxmoxVMs_LBDisabled(t *testing.T) {
	cfg := core.Config{
		ClusterName: "cluster",
		LBEnabled:   false,
	}
	vms := []proxmox.VMStatus{
		{VMID: 100, Name: "cluster-lb", Status: "running"},
		{VMID: 101, Name: "cluster-cp-1", Status: "running"},
	}

	hits := ClassifyProxmoxVMs(cfg, vms)

	// LB should be excluded when LBEnabled=false
	for _, h := range hits {
		if h.Name == "cluster-lb" {
			t.Errorf("LB VM should be excluded when LBEnabled=false, but found in hits: %v", hits)
		}
	}
	if len(hits) != 1 || hits[0].Name != "cluster-cp-1" {
		t.Errorf("expected only cp-1, got %v", hits)
	}
}

func TestClassifyProxmoxVMs_Empty(t *testing.T) {
	cfg := core.Config{ClusterName: "mycluster"}
	hits := ClassifyProxmoxVMs(cfg, nil)
	if len(hits) != 0 {
		t.Errorf("expected nil/empty hits, got %v", hits)
	}
}

func TestClassifyProxmoxVMs_StatusPreserved(t *testing.T) {
	cfg := core.Config{ClusterName: "c"}
	vms := []proxmox.VMStatus{
		{VMID: 101, Name: "c-cp-1", Status: "stopped"},
	}
	hits := ClassifyProxmoxVMs(cfg, vms)
	if len(hits) != 1 {
		t.Fatalf("expected 1 hit, got %d", len(hits))
	}
	if hits[0].St != "stopped" {
		t.Errorf("Status = %q, want \"stopped\"", hits[0].St)
	}
}

// ── FallbackVMRows ────────────────────────────────────────────────────────────

func TestFallbackVMRows(t *testing.T) {
	tests := []struct {
		name      string
		cfg       core.Config
		wantVMIDs []int
	}{
		{
			"single cp no lb no workers",
			core.Config{
				CPCount:         1,
				WorkerCount:     0,
				CPVMIDStart:     101,
				WorkerVMIDStart: 201,
				LBEnabled:       false,
			},
			[]int{101},
		},
		{
			"lb + 3cp + 2 workers",
			core.Config{
				CPCount:         3,
				WorkerCount:     2,
				CPVMIDStart:     101,
				WorkerVMIDStart: 201,
				LBEnabled:       true,
				LBVMID:          100,
			},
			[]int{100, 101, 102, 103, 201, 202},
		},
		{
			"lb disabled even with count>1",
			core.Config{
				CPCount:         2,
				WorkerCount:     1,
				CPVMIDStart:     101,
				WorkerVMIDStart: 201,
				LBEnabled:       false,
				LBVMID:          100,
			},
			// LB not included (LBEnabled=false OR CPCount<=1)
			[]int{101, 102, 201},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rows := FallbackVMRows(tc.cfg)
			if len(rows) != len(tc.wantVMIDs) {
				t.Fatalf("FallbackVMRows: len=%d, want %d", len(rows), len(tc.wantVMIDs))
			}
			for i, row := range rows {
				if row.VMID != tc.wantVMIDs[i] {
					t.Errorf("rows[%d].VMID = %d, want %d", i, row.VMID, tc.wantVMIDs[i])
				}
			}
		})
	}
}
