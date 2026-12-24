package main

import "testing"

func TestUptimeKumaTagForDB(t *testing.T) {
	cases := []struct {
		cfg      string
		readable bool
		image    string
		want     string
	}{
		{`{"type":"sqlite"}`, true, "louislam/uptime-kuma:2", "2-slim"},
		{`{"type":"embedded-mariadb"}`, true, "louislam/uptime-kuma:2", "2"},
		{`{"type":"mariadb","hostname":"db"}`, true, "", "2-slim"},
		{"", false, "", "2-slim"},                  // not installed yet
		{"", false, "louislam/uptime-kuma:2", "2"}, // installed but pod down: keep current tag
	}
	for _, c := range cases {
		if got := uptimeKumaTagForDB(c.cfg, c.readable, c.image); got != c.want {
			t.Errorf("uptimeKumaTagForDB(%q, %v, %q) = %q, want %q", c.cfg, c.readable, c.image, got, c.want)
		}
	}
}
