package doctor

import (
	"fmt"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// ── Summarize ─────────────────────────────────────────────────────────────────

func TestSummarize(t *testing.T) {
	tests := []struct {
		name  string
		items []Item
		want  string
	}{
		{
			name:  "empty slice",
			items: []Item{},
			want:  "0 ok",
		},
		{
			name: "all OK",
			items: []Item{
				{Status: OK},
				{Status: OK},
				{Status: OK},
			},
			want: "3 ok",
		},
		{
			name: "all fail",
			items: []Item{
				{Status: Fail},
				{Status: Fail},
			},
			want: "2 fail, 0 warn",
		},
		{
			name: "mixed — fail dominates",
			items: []Item{
				{Status: OK},
				{Status: Warn},
				{Status: Fail},
				{Status: OK},
			},
			want: "1 fail, 1 warn",
		},
		{
			name: "only warn",
			items: []Item{
				{Status: OK},
				{Status: OK},
				{Status: Warn},
			},
			want: "1 warn",
		},
		{
			name: "info items are not counted",
			items: []Item{
				{Status: Info},
				{Status: Info},
			},
			want: "0 ok",
		},
		{
			name: "mixed with info",
			items: []Item{
				{Status: OK},
				{Status: Info},
				{Status: Warn},
			},
			want: "1 warn",
		},
		{
			name: "multiple fails and warns",
			items: []Item{
				{Status: Fail},
				{Status: Fail},
				{Status: Warn},
				{Status: Warn},
				{Status: Warn},
			},
			want: "2 fail, 3 warn",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Summarize(tc.items)
			if got != tc.want {
				t.Errorf("Summarize(%v) = %q, want %q", tc.items, got, tc.want)
			}
		})
	}
}

// ── EstimateClusterBytes ──────────────────────────────────────────────────────

// ── errStr ────────────────────────────────────────────────────────────────────

func TestErrStr(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		fallback string
		want     string
	}{
		{"nil error returns fallback", nil, "no result", "no result"},
		{"non-nil error returns its message", fmt.Errorf("oops"), "fallback", "oops"},
		{"nil error with empty fallback", nil, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := errStr(tc.err, tc.fallback)
			if got != tc.want {
				t.Errorf("errStr(%v, %q) = %q, want %q", tc.err, tc.fallback, got, tc.want)
			}
		})
	}
}

// ── uniqueNonEmpty ────────────────────────────────────────────────────────────

func TestUniqueNonEmpty(t *testing.T) {
	tests := []struct {
		name string
		vals []string
		want []string
	}{
		{
			name: "no duplicates, no empty",
			vals: []string{"a", "b", "c"},
			want: []string{"a", "b", "c"},
		},
		{
			name: "removes empty strings",
			vals: []string{"a", "", "b"},
			want: []string{"a", "b"},
		},
		{
			name: "removes duplicates",
			vals: []string{"a", "a", "b"},
			want: []string{"a", "b"},
		},
		{
			name: "trims whitespace and deduplicates",
			vals: []string{"8.8.8.8", " 8.8.8.8 ", "1.1.1.1"},
			want: []string{"8.8.8.8", "1.1.1.1"},
		},
		{
			name: "all empty",
			vals: []string{"", " ", ""},
			want: nil,
		},
		{
			name: "no args",
			vals: []string{},
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := uniqueNonEmpty(tc.vals...)
			if len(got) != len(tc.want) {
				t.Errorf("uniqueNonEmpty(%v) = %v, want %v", tc.vals, got, tc.want)
				return
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("uniqueNonEmpty(%v)[%d] = %q, want %q", tc.vals, i, got[i], tc.want[i])
				}
			}
		})
	}
}

// ── checkConfigSanity (pure, no k8s client) ───────────────────────────────────

func TestCheckConfigSanity(t *testing.T) {
	tests := []struct {
		name       string
		cfg        core.Config
		wantStatus Status // expected status of first item that fails, or OK if all pass
		wantFail   bool   // whether any Fail item is expected
	}{
		{
			name: "minimal valid config",
			cfg: core.Config{
				CPCount:     1,
				WorkerCount: 0,
			},
			wantFail: false,
		},
		{
			name: "CPCount zero is a failure",
			cfg: core.Config{
				CPCount:     0,
				WorkerCount: 0,
			},
			wantFail: true,
		},
		{
			name: "negative CPCount is a failure",
			cfg: core.Config{
				CPCount:     -1,
				WorkerCount: 0,
			},
			wantFail: true,
		},
		{
			name: "even CPCount > 1 is a warning",
			cfg: core.Config{
				CPCount:     2,
				WorkerCount: 0,
			},
			wantFail: false,
		},
		{
			name: "negative WorkerCount is a failure",
			cfg: core.Config{
				CPCount:     1,
				WorkerCount: -1,
			},
			wantFail: true,
		},
		{
			name: "gateway equals CPIPStart is a failure",
			cfg: core.Config{
				CPCount:     1,
				WorkerCount: 0,
				CPIPStart:   "10.0.0.10",
				CPGateway:   "10.0.0.10",
			},
			wantFail: true,
		},
		{
			name: "LB enabled with empty VIP is a failure",
			cfg: core.Config{
				CPCount:     1,
				WorkerCount: 0,
				LBEnabled:   true,
				LBVIP:       "",
			},
			wantFail: true,
		},
		{
			name: "LB enabled with VIP set is fine",
			cfg: core.Config{
				CPCount:     1,
				WorkerCount: 0,
				LBEnabled:   true,
				LBVIP:       "10.0.0.50",
			},
			wantFail: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sec := checkConfigSanity(tc.cfg)
			hasFail := false
			for _, it := range sec.Items {
				if it.Status == Fail {
					hasFail = true
					break
				}
			}
			if hasFail != tc.wantFail {
				t.Errorf("checkConfigSanity(%+v): hasFail=%v, want %v; items=%v", tc.cfg, hasFail, tc.wantFail, sec.Items)
			}
		})
	}
}

// ── StatusText (Status constants) ────────────────────────────────────────────

func TestStatusConstants(t *testing.T) {
	// Verify the ordering is as documented: OK=0, Warn=1, Fail=2, Info=3
	if OK != 0 {
		t.Errorf("OK = %d, want 0", OK)
	}
	if Warn != 1 {
		t.Errorf("Warn = %d, want 1", Warn)
	}
	if Fail != 2 {
		t.Errorf("Fail = %d, want 2", Fail)
	}
	if Info != 3 {
		t.Errorf("Info = %d, want 3", Info)
	}
}
