package ha

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// Lab is the running cluster as the drill sees it.
type Lab interface {
	Stop(ctx context.Context, m Member) error  // hard, like a power cut; returns when the VM is off
	Start(ctx context.Context, m Member) error // returns when the VM runs, a load balancer when it does its work
	API(ctx context.Context) error             // one request through the cluster address
	// Nodes counts the nodes that have reported within the last seconds. The Ready
	// condition alone is not enough, it outlives a dead node by almost a minute.
	Nodes(ctx context.Context) (ready, total int, err error)
	// Unready lists the apps without all their pods and the volumes without all their copies.
	Unready(ctx context.Context) (apps, volumes []string, err error)
	PlaceApp(ctx context.Context, worker string) error      // runs the test app on that worker
	AppNode(ctx context.Context) (worker string, err error) // where the test app is ready, "" if nowhere
	AddressHolder(ctx context.Context) string               // load balancer that has the cluster address, "" if unknown
	Clean(ctx context.Context)                              // removes the test app
}

// Scenario is one failure to act out.
type Scenario struct {
	ID    string // lb | cp | worker | host
	Name  string
	Host  string
	Stop  []Member
	Skip  string // why it cannot be tested
	Moves bool   // the test app has to move to another worker
}

// Result of a scenario.
type Result struct {
	Scenario
	Outage   time.Duration // longest time in a row without an answer from the API
	Moved    time.Duration // until the test app ran on another worker
	Recovery time.Duration // until all nodes, apps and volumes were ready again
	Err      error
}

// Scenarios lists what can fail in this cluster: one load balancer, one control
// plane, one worker, and every Proxmox host with everything on it. holder is the
// load balancer with the cluster address: only its failure proves anything.
func Scenarios(rep Report, holder string) []Scenario {
	by := map[string][]Member{}
	for _, m := range rep.Members {
		by[m.Role] = append(by[m.Role], m)
	}
	cps, workers := by[RoleCP], by[RoleWorker]
	var out []Scenario
	if lbs := by[RoleLB]; len(lbs) > 1 {
		i := max(0, slices.IndexFunc(lbs, func(m Member) bool { return m.Name == holder }))
		out = append(out, Scenario{ID: "lb", Name: lbs[i].Name, Host: lbs[i].Host, Stop: lbs[i : i+1]})
	}
	if len(cps) > 0 && len(cps)+len(by[RoleExtCP]) > 2 {
		out = append(out, Scenario{ID: "cp", Name: cps[0].Name, Host: cps[0].Host, Stop: cps[:1]})
	}
	if len(workers) > 1 {
		out = append(out, Scenario{ID: "worker", Name: workers[0].Name, Host: workers[0].Host, Stop: workers[:1], Moves: true})
	}
	for _, imp := range rep.Impacts {
		s := Scenario{ID: "host", Name: imp.Host, Host: imp.Host}
		left := 0
		for _, m := range rep.Members {
			switch {
			case m.Host == imp.Host && m.Role != RoleExtCP:
				s.Stop = append(s.Stop, m)
				s.Moves = s.Moves || m.Role == RoleWorker
			case m.Role == RoleWorker:
				left++
			}
		}
		if len(s.Stop) == 0 {
			continue
		}
		s.Moves = s.Moves && left > 0
		if imp.Verdict == "down" {
			s.Skip = "the cluster would not survive this: " + strings.Join(imp.Notes, " ")
		}
		out = append(out, s)
	}
	return out
}

// Drill acts out scenarios one after the other.
type Drill struct {
	Lab  Lab
	Log  func(string)
	Step func(i int, s Scenario, state string, r *Result) // start | app | recover | apps | ok | failed | skipped

	Tick                    time.Duration // between two looks at the cluster
	Hold                    time.Duration // the failure lasts at least this long
	Settle                  time.Duration // the cluster must be healthy for this long before the next failure
	MoveLimit, RecoverLimit time.Duration
	AppLimit                time.Duration // for apps and volumes, after the nodes are back
	MaxOutage               time.Duration

	broken map[string]bool // apps that did not run before the test either
}

// NewDrill returns a drill with the usual times.
func NewDrill(lab Lab) *Drill {
	return &Drill{Lab: lab, Log: func(string) {}, Step: func(int, Scenario, string, *Result) {},
		Tick: 2 * time.Second, Hold: 30 * time.Second, Settle: 20 * time.Second, MoveLimit: 5 * time.Minute, RecoverLimit: 10 * time.Minute, AppLimit: 20 * time.Minute, MaxOutage: time.Minute}
}

// ErrUnhealthy means that the cluster was not fully healthy, so nothing (more) was switched off.
var ErrUnhealthy = errors.New("the cluster is not healthy")

// Run acts out all scenarios. Whatever was switched off is started again, also
// after a failure or when ctx ends. It stops early if the cluster does not
// recover: a second failure on top of the first would do real damage.
func (d *Drill) Run(ctx context.Context, all []Scenario) ([]Result, error) {
	defer func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		d.Lab.Clean(c)
	}()
	d.Log("→ Checking that everything is healthy before the first failure…")
	if _, err := d.healthy(ctx, min(d.RecoverLimit, 2*time.Minute)); err != nil {
		return nil, fmt.Errorf("%w, nothing was switched off: %w", ErrUnhealthy, err)
	}
	if err := d.baseline(ctx); err != nil {
		return nil, fmt.Errorf("%w, nothing was switched off: %w", ErrUnhealthy, err)
	}
	out := make([]Result, 0, len(all))
	for i, s := range all {
		if ctx.Err() != nil {
			break
		}
		if s.Skip != "" {
			r := Result{Scenario: s}
			d.Step(i, s, "skipped", &r)
			out = append(out, r)
			continue
		}
		r, recovered := d.one(ctx, i, s)
		state := "ok"
		if r.Err != nil {
			state = "failed"
		}
		d.Step(i, s, state, &r)
		out = append(out, r)
		if !recovered {
			return out, fmt.Errorf("%w after %s failed, the remaining tests were left out: %w", ErrUnhealthy, s.Name, r.Err)
		}
	}
	return out, ctx.Err()
}

func (d *Drill) one(ctx context.Context, i int, s Scenario) (r Result, recovered bool) {
	r = Result{Scenario: s}
	d.Step(i, s, "start", nil)
	if s.Moves {
		w := s.Stop[slices.IndexFunc(s.Stop, func(m Member) bool { return m.Role == RoleWorker })].Name
		d.Log("→ Starting a test app on " + w)
		if err := d.Lab.PlaceApp(ctx, w); err != nil {
			r.Err = fmt.Errorf("test app: %w", err)
			return r, true // nothing was switched off
		}
	}
	watch := d.watchAPI(ctx)
	failed := d.stopAll(ctx, s.Stop)
	if failed == nil {
		failed = d.during(ctx, i, s, &r)
	}
	outage, now := watch()
	r.Outage = outage
	switch {
	case failed != nil:
		r.Err = failed
	case now != nil:
		r.Err = fmt.Errorf("the Kubernetes API did not come back: %w", now)
	case outage > d.MaxOutage:
		r.Err = fmt.Errorf("the Kubernetes API was gone for %s", outage.Round(time.Second))
	}

	// from here on without ctx: the VMs must come back, whatever happened
	back := context.WithoutCancel(ctx)
	d.Step(i, s, "recover", nil)
	d.Log("→ Starting the VMs again…")
	if err := d.startAll(back, s.Stop); err != nil {
		r.Err = errors.Join(r.Err, err)
		return r, false
	}
	took, err := d.healthy(back, d.RecoverLimit)
	r.Recovery = took
	if err != nil {
		r.Err = errors.Join(r.Err, fmt.Errorf("not all nodes came back: %w", err))
		return r, false
	}
	d.Step(i, s, "apps", nil)
	d.Log("→ All nodes are back. Waiting for the apps and the copies of their data…")
	waited, err := d.steady(back, d.AppLimit, d.appsRun)
	r.Recovery += waited
	if err != nil {
		r.Err = errors.Join(r.Err, fmt.Errorf("the nodes are back, but not everything on them: %w", err))
		return r, false
	}
	d.Log("  ✓ apps and volumes are complete")
	return r, true
}

// during waits while the machines are off: until the test app has moved, and at least Hold.
func (d *Drill) during(ctx context.Context, i int, s Scenario, r *Result) error {
	start := time.Now()
	gone := map[string]bool{}
	for _, m := range s.Stop {
		gone[m.Name] = true
	}
	if s.Moves {
		d.Step(i, s, "app", nil)
		d.Log("→ Waiting until Kubernetes has moved the test app (usually one to two minutes)…")
	}
	for moved := !s.Moves; !moved || time.Since(start) < d.Hold; {
		if err := d.sleep(ctx); err != nil {
			return err
		}
		if moved {
			continue
		}
		if n, err := d.Lab.AppNode(ctx); err == nil && n != "" && !gone[n] {
			moved, r.Moved = true, time.Since(start)
			d.Log(fmt.Sprintf("  ✓ the test app runs on %s after %s", n, r.Moved.Round(time.Second)))
		} else if time.Since(start) > d.MoveLimit {
			return fmt.Errorf("the test app did not move to another worker within %s", d.MoveLimit)
		}
	}
	return nil
}

func (d *Drill) stopAll(ctx context.Context, ms []Member) error {
	return each(ms, func(m Member) error {
		d.Log("  → switching off " + m.Name)
		if err := d.Lab.Stop(ctx, m); err != nil {
			return fmt.Errorf("switch off %s: %w", m.Name, err)
		}
		return nil
	})
}

func (d *Drill) startAll(ctx context.Context, ms []Member) error {
	return each(ms, func(m Member) error {
		var err error
		for range 5 { // a busy host may refuse at first
			c, cancel := context.WithTimeout(ctx, 2*time.Minute)
			err = d.Lab.Start(c, m)
			cancel()
			if err == nil {
				d.Log("  ✓ " + m.Name + " started")
				return nil
			}
			_ = d.sleep(ctx)
		}
		return fmt.Errorf("start %s – please start it in Proxmox: %w", m.Name, err)
	})
}

func each(ms []Member, f func(Member) error) error {
	errs := make([]error, len(ms))
	var wg sync.WaitGroup
	for i, m := range ms {
		wg.Go(func() { errs[i] = f(m) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// watchAPI asks the API all the time. The returned function ends that and
// reports the longest gap and whether the API answers now.
func (d *Drill) watchAPI(ctx context.Context) func() (time.Duration, error) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var longest time.Duration
	var last error
	go func() {
		defer close(done)
		ok := time.Now()
		for {
			err := d.Lab.API(ctx)
			if ctx.Err() != nil { // aborted by us, says nothing about the API
				return
			}
			if last = err; err == nil {
				if gap := time.Since(ok); gap > longest {
					longest = gap
				}
				ok = time.Now()
			} else if gap := time.Since(ok); gap > longest {
				longest = gap
			}
			_ = d.sleep(ctx)
		}
	}()
	return func() (time.Duration, error) {
		cancel()
		<-done
		if longest < 2*d.Tick { // just the time between two requests
			longest = 0
		}
		return longest, last
	}
}

// healthy waits until the API answers and all nodes are ready, without a break
// for Settle: two failures at once are more than most clusters can take.
func (d *Drill) healthy(ctx context.Context, limit time.Duration) (time.Duration, error) {
	return d.steady(ctx, limit, d.nodesReady)
}

func (d *Drill) nodesReady(ctx context.Context) error {
	ready, total, err := d.Lab.Nodes(ctx)
	if err == nil {
		err = d.Lab.API(ctx)
	}
	if err == nil && ready < total {
		err = fmt.Errorf("%d of %d nodes are ready", ready, total)
	}
	return err
}

// baseline remembers the apps that do not run before the first failure, they
// must not count against it. A volume without all its copies stops the test:
// the failure could hit the last one.
func (d *Drill) baseline(ctx context.Context) error {
	d.broken = nil
	if _, err := d.steady(ctx, min(d.AppLimit, 5*time.Minute), d.volumesComplete); err != nil {
		return err
	}
	apps, _, err := d.Lab.Unready(ctx)
	if err != nil {
		return err
	}
	d.broken = map[string]bool{}
	for _, a := range apps {
		d.broken[a] = true
	}
	if len(apps) > 0 {
		d.Log("  ⚠ these do not run completely, the test ignores them: " + strings.Join(apps, ", "))
	}
	return nil
}

func (d *Drill) volumesComplete(ctx context.Context) error {
	_, volumes, err := d.Lab.Unready(ctx)
	if err == nil && len(volumes) > 0 {
		err = fmt.Errorf("volumes without all their copies: %s", strings.Join(volumes, ", "))
	}
	return err
}

func (d *Drill) appsRun(ctx context.Context) error {
	if err := d.nodesReady(ctx); err != nil {
		return err
	}
	apps, volumes, err := d.Lab.Unready(ctx)
	if err != nil {
		return err
	}
	apps = slices.DeleteFunc(apps, func(a string) bool { return d.broken[a] })
	switch {
	case len(apps) > 0:
		return fmt.Errorf("not running yet: %s", strings.Join(apps, ", "))
	case len(volumes) > 0:
		return fmt.Errorf("volumes without all their copies: %s", strings.Join(volumes, ", "))
	}
	return nil
}

// steady waits until check finds nothing for Settle without a break. It returns
// how long that took, without the Settle at the end.
func (d *Drill) steady(ctx context.Context, limit time.Duration, check func(context.Context) error) (time.Duration, error) {
	start := time.Now()
	var good time.Time // fine since
	for {
		err := check(ctx)
		switch {
		case err != nil:
			good = time.Time{}
		case good.IsZero():
			good = time.Now()
		case time.Since(good) >= d.Settle:
			return good.Sub(start), nil
		}
		if time.Since(start) > limit {
			if err == nil {
				err = errors.New("no stable answer")
			}
			return time.Since(start), err
		}
		if serr := d.sleep(ctx); serr != nil {
			return time.Since(start), serr
		}
	}
}

func (d *Drill) sleep(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d.Tick):
		return nil
	}
}
