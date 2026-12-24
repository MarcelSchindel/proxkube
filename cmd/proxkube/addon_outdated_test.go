package main

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.10.0", "1.9.3", 1},
		{"v2.0.0", "2.0.0", 0},
		{"1.2", "1.2.1", -1},
		{"3.1.0-rc.1", "3.1.0", -1},
		{"3.1.0", "3.1.0-rc.1", 1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
