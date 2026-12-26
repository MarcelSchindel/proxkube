package hetzner

import (
	"context"
	"testing"
	"time"
)

const cancelCall = "POST /server/7/cancellation"

// orderToKeep places an order that is delivered later and cancelled 4 hours after that.
func orderToKeep(t *testing.T) (*fakeRobot, *Orders) {
	t.Helper()
	f, o := startRobot(t)
	r := goodOrder()
	r.KeepHours = 4
	if _, err := o.Place(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return f, o
}

func deliver(f *fakeRobot) {
	f.ordered = []string{`{"transaction":{"id":"B1","date":"2026-01-01T00:00:00+00:00","status":"ready","server_number":7,"server_ip":"192.0.2.7","product":{"id":42}}}`}
	f.servers = []string{`{"server":{"server_number":7,"server_ip":"192.0.2.7"}}`}
}

func due(t *testing.T, o *Orders) (cancelled, open int) {
	t.Helper()
	done, open, err := o.CancelDue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return len(done), open
}

func TestCancelAfterDelivery(t *testing.T) {
	f, o := orderToKeep(t)
	f.clock = 10 * time.Hour // long wait for the delivery does not count
	due(t, o)
	if n, open := due(t, o); n != 0 || open != 1 {
		t.Fatalf("before the delivery: %d cancelled, %d open", n, open)
	}
	deliver(f)
	due(t, o)
	f.clock += 3*time.Hour + 50*time.Minute
	if n, _ := due(t, o); n != 0 || f.count(cancelCall) != 0 {
		t.Fatal("cancelled too early")
	}
	f.clock += 20 * time.Minute
	if n, open := due(t, o); n != 1 || open != 0 {
		t.Fatalf("%d cancelled, %d open", n, open)
	}
	due(t, o)
	if n := f.count(cancelCall); n != 1 {
		t.Errorf("%d cancellations were sent", n)
	}
	if c, err := o.Costs(context.Background()); err != nil || !c[0].Cancelled || c[0].CancelAt != nil {
		t.Errorf("costs = %+v, %v", c, err)
	}
}

func TestCancelPlanCanBeChangedAndWithdrawn(t *testing.T) {
	f, o := orderToKeep(t)
	deliver(f)
	due(t, o)
	if err := o.Plan(context.Background(), "B1", 0); err != nil {
		t.Fatal(err)
	}
	f.clock = 100 * time.Hour
	if n, open := due(t, o); n != 0 || open != 0 {
		t.Errorf("withdrawn plan: %d cancelled, %d open", n, open)
	}
	if err := o.Plan(context.Background(), "B1", 2); err != nil {
		t.Fatal(err)
	}
	if n, open := due(t, o); n != 0 || open != 1 {
		t.Errorf("new plan counts from now: %d cancelled, %d open", n, open)
	}
	for _, bad := range []float64{-1, MaxKeepHours + 1} {
		if o.Plan(context.Background(), "B1", bad) == nil {
			t.Errorf("%v hours accepted", bad)
		}
	}
	if o.Plan(context.Background(), "", 2) == nil || o.Plan(context.Background(), "B2", 2) == nil {
		t.Error("plan for an unknown order accepted")
	}
}

func TestFailedCancellationIsTriedAgain(t *testing.T) {
	f, o := orderToKeep(t)
	deliver(f)
	due(t, o)
	f.clock, f.failCancel = 5*time.Hour, true
	if _, open, err := o.CancelDue(context.Background()); err == nil || open != 1 {
		t.Fatalf("open = %d, err = %v", open, err)
	}
	if l, _ := o.load(); l[0].CancelError == "" || l[0].CancelDone {
		t.Errorf("record = %+v", l[0])
	}
	f.failCancel = false
	if n, open := due(t, o); n != 1 || open != 0 {
		t.Errorf("%d cancelled, %d open", n, open)
	}
}

func TestCancelNowChecksTheAddress(t *testing.T) {
	f, o := startRobot(t)
	for _, ip := range []string{"", "192.0.2.8"} {
		if err := o.Client.CancelNow(context.Background(), 7, ip); err == nil || f.count(cancelCall) != 0 {
			t.Errorf("address %q was accepted", ip)
		}
	}
	if err := o.Client.CancelNow(context.Background(), 7, "192.0.2.7"); err != nil || !f.cancelled {
		t.Errorf("err = %v", err)
	}
	if err := o.Client.CancelNow(context.Background(), 7, "192.0.2.7"); err != nil || f.count(cancelCall) != 1 {
		t.Errorf("already cancelled: %v", err)
	}
}

// Cancelled by hand: the planned cancellation must neither run nor stay open.
func TestCancelNowEndsThePlan(t *testing.T) {
	f, o := orderToKeep(t)
	deliver(f)
	due(t, o)
	if err := o.CancelNow(context.Background(), 7, "192.0.2.8"); err == nil || f.count(cancelCall) != 0 {
		t.Errorf("wrong address: %v", err)
	}
	if _, open := due(t, o); open != 1 {
		t.Errorf("the plan is gone although nothing was cancelled")
	}
	if err := o.CancelNow(context.Background(), 7, "192.0.2.7"); err != nil || f.count(cancelCall) != 1 {
		t.Fatalf("%v, %d calls", err, f.count(cancelCall))
	}
	f.clock = 5 * time.Hour
	if n, open := due(t, o); n != 0 || open != 0 || f.count(cancelCall) != 1 {
		t.Errorf("%d cancelled again, %d open", n, open)
	}
}

func TestCancelNowOfAServerOrderedInRobot(t *testing.T) {
	f, o := startRobot(t)
	deliver(f)
	if err := o.CancelNow(context.Background(), 7, "192.0.2.7"); err != nil || f.count(cancelCall) != 1 {
		t.Errorf("%v, %d calls", err, f.count(cancelCall))
	}
}
