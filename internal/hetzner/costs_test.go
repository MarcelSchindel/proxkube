package hetzner

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestUsageIsHourlyWithMonthlyCap(t *testing.T) {
	at := func(m time.Month, d, h int) time.Time { return time.Date(2026, m, d, h, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		name         string
		from, to     time.Time
		hourly       float64
		total, month float64
	}{
		{"ten hours", at(5, 3, 0), at(5, 3, 10), 0.1, 1, 1},
		{"capped", at(5, 1, 0), at(5, 31, 23), 0.1, 40, 40},
		{"across the month", at(5, 31, 14), at(6, 1, 5), 0.1, 1.5, 0.5},
		{"capped month, then hours", at(4, 1, 0), at(5, 1, 10), 0.1, 41, 1},
		{"no hourly price", at(5, 3, 0), at(5, 4, 0), 0, 40, 40},
		{"not started", at(5, 3, 0), at(5, 2, 0), 0.1, 0, 0},
	} {
		if total, month := usage(c.from, c.to, c.hourly, 40); math.Abs(total-c.total) > 1e-9 || math.Abs(month-c.month) > 1e-9 {
			t.Errorf("%s: total %v, month %v", c.name, total, month)
		}
	}
}

func TestCostsFollowTheServer(t *testing.T) {
	f, o := startRobot(t)
	start := time.Now().UTC().Add(-10 * time.Hour)
	if err := o.save([]Record{
		{Time: start, State: orderPlaced, Status: "ready", Market: true, Product: "42", Name: "Server Auction", Transaction: "B1", Server: 7, Hourly: 0.1, Monthly: 40},
		{Time: start, State: orderRejected, Product: "43"},
	}); err != nil {
		t.Fatal(err)
	}
	f.servers = []string{`{"server":{"server_number":7,"cancelled":true}}`, `{"server":{"server_number":8,"product":"AX42","dc":"HEL1-DC2"}}`}
	list, err := o.Costs(context.Background())
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v, %v", list, err)
	}
	if c := list[0]; math.Abs(c.Total-1) > 0.01 || !c.Known || !c.Cancelled || c.End != nil || c.Name != "Server Auction #42" {
		t.Errorf("ordered server = %+v", c)
	}
	if c := list[1]; c.Known || c.Server != 8 || c.Country != "FI" {
		t.Errorf("other server = %+v", c)
	}
	// Once the server is gone the counter stops, also in later runs.
	f.servers = nil
	first, err := o.Costs(context.Background())
	if err != nil || len(first) != 1 || first[0].End == nil {
		t.Fatalf("%+v, %v", first, err)
	}
	f.clock = 48 * time.Hour
	_, _ = o.Costs(context.Background())
	if later, _ := o.Costs(context.Background()); later[0].Total != first[0].Total {
		t.Errorf("the counter went on: %v → %v", first[0].Total, later[0].Total)
	}
}
