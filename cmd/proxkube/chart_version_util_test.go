package main

import "testing"

func TestCanonicalSemver(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"1.2.3", "v1.2.3"},
		{"v1.2.3", "v1.2.3"},
		{"  v1.2.3  ", "v1.2.3"},
		{"1.2.3-rc.1", "v1.2.3-rc.1"},
		{"not-a-version", ""},
		{"", ""},
		{"1.2", "v1.2"},
	}
	for _, tc := range cases {
		if got := canonicalSemver(tc.in); got != tc.want {
			t.Errorf("canonicalSemver(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsPrereleaseVersion(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"1.2.3", false},
		{"v1.2.3", false},
		{"1.2.3-rc.1", true},
		{"v2.0.0-alpha", true},
		{"nonsense", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isPrereleaseVersion(tc.in); got != tc.want {
			t.Errorf("isPrereleaseVersion(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestPickLatestChartVersion(t *testing.T) {
	tests := []struct {
		name      string
		versions  []string
		installed string
		want      string
	}{
		{
			name:      "plain semver picks max",
			versions:  []string{"1.0.0", "1.2.0", "1.1.5"},
			installed: "1.0.0",
			want:      "1.2.0",
		},
		{
			name:      "prerelease skipped when installed is stable",
			versions:  []string{"1.0.0", "2.0.0-rc.1"},
			installed: "1.0.0",
			want:      "1.0.0",
		},
		{
			name:      "prerelease allowed when installed is prerelease",
			versions:  []string{"1.0.0", "2.0.0-rc.1", "2.0.0-rc.2"},
			installed: "1.0.0-rc.1",
			want:      "2.0.0-rc.2",
		},
		{
			name:      "invalid entries ignored",
			versions:  []string{"garbage", "1.5.0", "also-bad"},
			installed: "1.0.0",
			want:      "1.5.0",
		},
		{
			name:      "empty list returns empty",
			versions:  []string{},
			installed: "1.0.0",
			want:      "",
		},
		{
			name:      "raw form preserved (no v prefix added)",
			versions:  []string{"1.2.0"},
			installed: "1.0.0",
			want:      "1.2.0",
		},
		{
			name:      "v-prefixed raw form preserved",
			versions:  []string{"v1.2.0"},
			installed: "1.0.0",
			want:      "v1.2.0",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := pickLatestChartVersion(tc.versions, tc.installed); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIsNewerChartVersion(t *testing.T) {
	cases := []struct {
		installed, latest string
		want              bool
	}{
		{"1.0.0", "1.0.0", false},
		{"1.0.0", "1.0.1", true},
		{"1.0.0", "0.9.0", false},
		{"v1.0.0", "v1.1.0", true},
		{"1.0.0", "2.0.0-rc.1", true},
		{"", "1.0.0", false},
		{"1.0.0", "", false},
		{"garbage", "other-garbage", true},
		{"garbage", "garbage", false},
	}
	for _, tc := range cases {
		if got := isNewerChartVersion(tc.installed, tc.latest); got != tc.want {
			t.Errorf("isNewerChartVersion(%q, %q) = %v, want %v", tc.installed, tc.latest, got, tc.want)
		}
	}
}
