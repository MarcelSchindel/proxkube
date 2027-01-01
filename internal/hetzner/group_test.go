package hetzner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// groupRobot answers for servers 1–3 and one vSwitch.
type groupRobot struct {
	mu       sync.Mutex
	dc       string // of server 3
	vswitch  bool
	attached bool
	polls    int
	calls    []string
}

func (g *groupRobot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	_ = r.ParseForm()
	call := r.Method + " " + r.URL.Path
	g.calls = append(g.calls, call+" "+r.PostForm.Encode())
	var n int
	if _, err := fmt.Sscanf(call, "GET /server/%d", &n); err == nil {
		dc := "FSN1-DC" + fmt.Sprint(n)
		if n == 3 && g.dc != "" {
			dc = g.dc
		}
		fmt.Fprintf(w, `{"server":{"server_number":%d,"server_ip":"192.0.2.%d","dc":%q,"status":"ready","rescue":true}}`, n, n, dc)
		return
	}
	status := func() string {
		if !g.attached {
			return ""
		}
		g.polls++
		s := "in process"
		if g.polls > 2 {
			s = "ready"
		}
		return fmt.Sprintf(`{"server_number":1,"status":%[1]q},{"server_number":2,"status":%[1]q},{"server_number":3,"status":%[1]q}`, s)
	}
	switch call {
	case "GET /key":
		fmt.Fprint(w, "[]")
	case "POST /key":
		fmt.Fprint(w, `{"key":{"fingerprint":"aa:bb"}}`)
	case "GET /vswitch":
		fmt.Fprint(w, `[{"id":1,"name":"other","vlan":4000,"cancelled":false},{"id":2,"name":"proxkube-lab","vlan":4001,"cancelled":true}]`)
	case "POST /vswitch":
		g.vswitch = true
		fmt.Fprintf(w, `{"id":5,"name":"proxkube-lab","vlan":%s,"cancelled":false,"server":[]}`, r.PostForm.Get("vlan"))
	case "POST /vswitch/5/server":
		g.attached = true
		w.WriteHeader(http.StatusCreated)
	case "GET /vswitch/5":
		fmt.Fprintf(w, `{"id":5,"name":"proxkube-lab","vlan":4002,"cancelled":false,"server":[%s]}`, status())
	default:
		http.Error(w, "unexpected "+call, http.StatusTeapot)
	}
}

func newGroup(t *testing.T, r *groupRobot) (*Group, []*fakeServer) {
	t.Helper()
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "ws", "pw")
	if err != nil {
		t.Fatal(err)
	}
	g := &Group{Client: c, Cluster: "lab", Log: func(string) {}}
	servers := make([]*fakeServer, 3)
	for i := range servers {
		servers[i] = &fakeServer{system: "rescue", kvm: "kvm=1\n", node: NodeName(i)}
		g.Members = append(g.Members, &Member{Request: Request{Server: i + 1, Fresh: true}, Provisioner: &Provisioner{
			Client: c, Remote: servers[i], PublicKey: testKey, Log: func(string) {},
			Wait: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
		}})
	}
	return g, servers
}

func TestGroupBecomesOneCluster(t *testing.T) {
	r := &groupRobot{}
	g, servers := newGroup(t, r)
	var events []string
	g.Emit = func(e Event) { events = append(events, e.ID) }
	hosts, err := g.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 3 || hosts[0].TokenSecret == "" || hosts[1].TokenSecret != "" || hosts[2].Node != "pve3" || hosts[2].IP != "192.0.2.3" {
		t.Errorf("hosts = %+v", hosts)
	}
	if got := strings.Join(events, " "); got != "network cluster token" {
		t.Errorf("events = %s", got)
	}
	all := strings.Join(r.calls, "\n")
	for _, want := range []string{"POST /vswitch name=proxkube-lab&vlan=4002", "POST /vswitch/5/server server%5B%5D=1&server%5B%5D=2&server%5B%5D=3"} {
		if strings.Count(all, want) != 1 {
			t.Errorf("not exactly one %q in\n%s", want, all)
		}
	}
	for i, s := range servers {
		checkScripts(t, i, s)
	}
	if !strings.Contains(strings.Join(servers[1].scripts, "\n"), "'10.10.10.8 ssh-ed25519 AAAAnewkey'") {
		t.Error("the joining server does not know the first one's host key")
	}

	// Again: nothing is installed twice, nothing is ordered at Hetzner again.
	for _, s := range servers {
		s.jobs = nil
	}
	if _, err := g.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(servers[0].jobs, " "), "installimage") {
		t.Errorf("second run erased a server: %v", servers[0].jobs)
	}
}

// checkScripts looks at everything that was run on server i.
func checkScripts(t *testing.T, i int, s *fakeServer) {
	t.Helper()
	jobs := regexp.MustCompile(`-[0-9a-f]{8}`).ReplaceAllString(strings.Join(s.jobs, " "), "")
	last := "cluster-join"
	if i == 0 {
		last = "cluster-create"
	}
	if want := "installimage pve-kernel pve tune private-net wait-peers " + last; jobs != want {
		t.Errorf("%s: jobs %s", NodeName(i), jobs)
	}
	text := strings.Join(s.scripts, "\n")
	for _, want := range []string{"HOSTNAME " + NodeName(i) + ".proxkube.internal", fmt.Sprintf("address 10.10.10.%d/24", 8+i), "PORT=vlan4002"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s: scripts lack %q", NodeName(i), want)
		}
	}
	if m := regexp.MustCompile(`@@[A-Z_]+@@`).FindString(text); m != "" {
		t.Errorf("%s: placeholder %s left", NodeName(i), m)
	}
	for _, body := range s.scripts {
		if out, err := exec.Command("bash", "-n", "-c", body).CombinedOutput(); err != nil {
			t.Errorf("%s: %v %s", NodeName(i), err, out)
		}
	}
}

func TestGroupChecksBeforeErasing(t *testing.T) {
	untouched := func(name string, servers []*fakeServer) {
		for _, s := range servers {
			if len(s.jobs) > 0 {
				t.Errorf("%s: a server was touched: %v", name, s.jobs)
			}
		}
	}
	g, servers := newGroup(t, &groupRobot{dc: "HEL1-DC2"})
	if _, err := g.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "location") {
		t.Errorf("different locations: %v", err)
	}
	untouched("location", servers)

	g, servers = newGroup(t, &groupRobot{})
	g.Members = g.Members[:2]
	if _, err := g.Run(context.Background()); err == nil {
		t.Error("two servers were accepted")
	}
	untouched("two", servers)

	g, servers = newGroup(t, &groupRobot{})
	servers[1].system, g.Members[1].Request.Fresh = "other", false
	if _, err := g.Run(context.Background()); !errors.Is(err, ErrNeedsConfirmation) {
		t.Errorf("no consent: %v", err)
	}
	if len(servers[1].jobs) > 0 {
		t.Error("the server without consent was erased")
	}
}

func TestPlanGroupSizes(t *testing.T) {
	s := PlanGroupSizes([]Host{{RAMMiB: 128000, Cores: 16, PoolGB: 900}, {RAMMiB: 64000, Cores: 8, PoolGB: 380}, {RAMMiB: 64000, Cores: 12, PoolGB: 380}})
	if s.Workers != 3 || s.WorkerCores != 8 || s.WorkerMemory+s.CPMemory+512 > 64000-4096 || s.WorkerDiskGB > 240 {
		t.Errorf("%+v", s)
	}
}

func TestSite(t *testing.T) {
	for in, want := range map[string]string{"FSN1-DC5": "FSN", "FSN1": "FSN", "HEL1-DC2": "HEL", "nbg1-dc3": "NBG"} {
		if got := Site(in); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
}

func TestKeepNames(t *testing.T) {
	for _, c := range []struct {
		names []string
		want  string
	}{
		{[]string{"", "", ""}, "[1 2 3]"},
		{[]string{"pve3", "pve1", "pve2"}, "[2 3 1]"},
		{[]string{"", "pve1", ""}, "[2 1 3]"},
		{[]string{"pve9", "pve", "pve2"}, "[1 3 2]"}, // names that do not fit: prepare says so
		{[]string{"pve2", "pve2", ""}, "[2 1 3]"},
	} {
		got := []int{}
		for _, r := range KeepNames([]Request{{Server: 1}, {Server: 2}, {Server: 3}}, c.names) {
			got = append(got, r.Server)
		}
		if fmt.Sprint(got) != c.want {
			t.Errorf("%v: %v, want %s", c.names, got, c.want)
		}
	}
}
