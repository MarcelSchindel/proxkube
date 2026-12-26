package ha

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeLab is a cluster of three hosts whose quorum follows from what is switched off.
type fakeLab struct {
	mu       sync.Mutex
	members  []Member
	off      map[string]bool
	app      string
	stuckApp bool   // the test app does not move
	broken   string // this VM never becomes ready again
	maxOff   int
	stops    []string
	cleaned  bool
	onStop   func()

	badApps, badVolumes []string
	slow                int // so many looks until apps and volumes are back
}

func threeHosts() []Member {
	return []Member{
		{Name: "lb", Role: RoleLB, Host: "pve1"}, {Name: "lb-2", Role: RoleLB, Host: "pve2"},
		{Name: "cp-1", Role: RoleCP, Host: "pve1"}, {Name: "cp-2", Role: RoleCP, Host: "pve2"}, {Name: "cp-3", Role: RoleCP, Host: "pve3"},
		{Name: "worker-1", Role: RoleWorker, Host: "pve1"}, {Name: "worker-2", Role: RoleWorker, Host: "pve2"}, {Name: "worker-3", Role: RoleWorker, Host: "pve3"},
	}
}

func (f *fakeLab) Stop(_ context.Context, m Member) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.off[m.Name] = true
	f.maxOff = max(f.maxOff, len(f.off))
	f.stops = append(f.stops, m.Name)
	if f.onStop != nil {
		f.onStop()
	}
	return nil
}

func (f *fakeLab) Start(ctx context.Context, m Member) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() == nil {
		delete(f.off, m.Name)
	}
	return ctx.Err()
}

func (f *fakeLab) API(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cps, lbs := 0, 0
	for _, m := range f.members {
		if !f.off[m.Name] {
			switch m.Role {
			case RoleCP:
				cps++
			case RoleLB:
				lbs++
			}
		}
	}
	if cps < 2 || lbs < 1 {
		return errors.New("connection refused")
	}
	return nil
}

func (f *fakeLab) Nodes(context.Context) (ready, total int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.members {
		if m.Role != RoleLB {
			total++
			if !f.off[m.Name] && (f.broken != m.Name || !slices.Contains(f.stops, m.Name)) {
				ready++
			}
		}
	}
	return ready, total, nil
}

func (f *fakeLab) Unready(context.Context) (apps, volumes []string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	apps = append(apps, f.badApps...)
	if len(f.stops) > 0 && f.slow > 0 { // back a while after the nodes
		f.slow--
		return append(apps, "x/shop"), []string{"x/data"}, nil
	}
	return apps, f.badVolumes, nil
}

func (f *fakeLab) PlaceApp(_ context.Context, w string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.app = w
	return nil
}

func (f *fakeLab) AppNode(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.off[f.app] && !f.stuckApp {
		for _, m := range f.members {
			if m.Role == RoleWorker && !f.off[m.Name] {
				f.app = m.Name
			}
		}
	}
	return f.app, nil
}

func (f *fakeLab) AddressHolder(context.Context) string { return "lb" }
func (f *fakeLab) Clean(context.Context)                { f.cleaned = true }

func newDrill(f *fakeLab) (*Drill, *[]string) {
	f.off = map[string]bool{}
	if f.members == nil {
		f.members = threeHosts()
	}
	var steps []string
	d := NewDrill(f)
	d.Tick, d.Hold, d.Settle, d.MoveLimit, d.RecoverLimit, d.AppLimit, d.MaxOutage = time.Millisecond, 10*time.Millisecond, 3*time.Millisecond, 60*time.Millisecond, 200*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	d.Step = func(_ int, s Scenario, state string, _ *Result) {
		steps = append(steps, s.ID+":"+s.Name+":"+state)
	}
	return d, &steps
}

func report(ms []Member) Report {
	return Analyze(Input{Members: ms, PVEVotes: []string{"pve1", "pve2", "pve3"}, LBEnabled: true})
}

func TestScenariosCoverEveryFailure(t *testing.T) {
	three := Scenarios(report(threeHosts()), "lb-2")
	got := make([]string, 0, len(three))
	for _, s := range three {
		got = append(got, fmt.Sprintf("%s:%s:%d:%v:%v", s.ID, s.Name, len(s.Stop), s.Moves, s.Skip != ""))
	}
	want := "lb:lb-2:1:false:false cp:cp-1:1:false:false worker:worker-1:1:true:false host:pve1:3:true:false host:pve2:3:true:false host:pve3:2:true:false"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
	// everything on one host: its failure must not be acted out
	one := threeHosts()
	for i := range one {
		one[i].Host = "pve1"
	}
	all := Scenarios(Analyze(Input{Members: one, PVEVotes: []string{"pve1"}, LBEnabled: true}), "")
	if last := all[len(all)-1]; last.ID != "host" || last.Skip == "" {
		t.Errorf("fatal failure is not skipped: %+v", last)
	}
	// one of each: nothing can take over
	if s := Scenarios(Report{Members: []Member{{Name: "cp-1", Role: RoleCP}, {Name: "w", Role: RoleWorker}, {Name: "lb", Role: RoleLB}}}, ""); len(s) != 0 {
		t.Errorf("scenarios without redundancy: %+v", s)
	}
}

func TestDrillSurvives(t *testing.T) {
	f := &fakeLab{}
	d, steps := newDrill(f)
	res, err := d.Run(context.Background(), Scenarios(report(f.members), "lb"))
	if err != nil || len(res) != 6 {
		t.Fatalf("%v, %d results", err, len(res))
	}
	for _, r := range res {
		if r.Err != nil || (r.Moves && r.Moved == 0) {
			t.Errorf("%s: %+v", r.Name, r)
		}
	}
	if len(f.off) != 0 || f.maxOff != 3 || !f.cleaned {
		t.Errorf("still off: %v, at most %d off at once, cleaned %v", f.off, f.maxOff, f.cleaned)
	}
	if got := strings.Join((*steps)[:4], " "); got != "lb:lb:start lb:lb:recover lb:lb:apps lb:lb:ok" {
		t.Errorf("steps: %s", got)
	}
}

func TestDrillStopsWhenTheClusterDoesNotRecover(t *testing.T) {
	f := &fakeLab{broken: "cp-1"}
	d, _ := newDrill(f)
	res, err := d.Run(context.Background(), Scenarios(report(f.members), "lb"))
	if !errors.Is(err, ErrUnhealthy) || len(res) != 2 || slices.Contains(f.stops, "worker-1") {
		t.Errorf("err = %v, %d results, switched off %v", err, len(res), f.stops)
	}
	if len(f.off) != 0 {
		t.Errorf("still off: %v", f.off)
	}
}

func TestDrillReportsFailures(t *testing.T) {
	f := &fakeLab{stuckApp: true}
	d, _ := newDrill(f)
	all := Scenarios(report(f.members), "lb")
	res, err := d.Run(context.Background(), all[2:3])
	if err != nil || len(res) != 1 || res[0].Err == nil || !strings.Contains(res[0].Err.Error(), "did not move") {
		t.Errorf("app that stays: %v %+v", err, res)
	}
	// two control planes at once: the API is gone, and that must be noticed
	f = &fakeLab{}
	d, _ = newDrill(f)
	res, _ = d.Run(context.Background(), []Scenario{{ID: "host", Name: "both", Stop: f.members[2:4]}})
	if len(res) != 1 || res[0].Err == nil || res[0].Outage == 0 || len(f.off) != 0 {
		t.Errorf("lost quorum: %+v, off %v", res, f.off)
	}
}

func TestDrillNeedsHealthyCluster(t *testing.T) {
	f := &fakeLab{}
	d, _ := newDrill(f)
	f.off["worker-2"] = true
	if _, err := d.Run(context.Background(), Scenarios(report(f.members), "lb")); !errors.Is(err, ErrUnhealthy) || len(f.stops) != 0 {
		t.Errorf("err = %v, switched off %v", err, f.stops)
	}
}

// Closing the app in the middle of a failure must not leave machines switched off.
func TestDrillRestoresWhenCancelled(t *testing.T) {
	f := &fakeLab{}
	d, _ := newDrill(f)
	ctx, cancel := context.WithCancel(context.Background())
	f.onStop = cancel
	res, err := d.Run(ctx, Scenarios(report(f.members), "lb"))
	if err == nil || len(f.off) != 0 || !f.cleaned {
		t.Errorf("err = %v, off = %v, results = %+v", err, f.off, res)
	}
}

// The nodes are ready long before the apps: the next failure has to wait.
func TestDrillWaitsForApps(t *testing.T) {
	f := &fakeLab{slow: 5, badApps: []string{"x/broken-before"}}
	d, _ := newDrill(f)
	all := Scenarios(report(f.members), "lb")
	if res, err := d.Run(context.Background(), all[:1]); err != nil || res[0].Err != nil || f.slow != 0 {
		t.Errorf("%v %+v, slow = %d", err, res, f.slow)
	}
	f = &fakeLab{slow: 1 << 30}
	d, _ = newDrill(f)
	if res, err := d.Run(context.Background(), all[:2]); !errors.Is(err, ErrUnhealthy) || len(res) != 1 || len(f.stops) != 1 || !strings.Contains(err.Error(), "x/shop") {
		t.Errorf("went on without the apps: %v %+v", err, res)
	}
	f = &fakeLab{badVolumes: []string{"x/data"}}
	d, _ = newDrill(f)
	if _, err := d.Run(context.Background(), all); !errors.Is(err, ErrUnhealthy) || len(f.stops) != 0 {
		t.Errorf("switched off %v with an incomplete volume: %v", f.stops, err)
	}
}
