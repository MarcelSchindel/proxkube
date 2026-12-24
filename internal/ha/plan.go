package ha

import (
	"fmt"
	"sort"
	"strings"
)

// PlanOptions are the wizard's choices.
type PlanOptions struct {
	Hosts        []string // Proxmox nodes to use (empty = all online nodes)
	ExternalCPs  int      // control planes on devices outside Proxmox (0 or 1)
	Workers      int
	CPMemMiB     int
	WorkerMemMiB int
	LBMemMiB     int
	LBCount      int // 1 or 2
}

// Placement is the result: one entry per VM, in VM order.
type Placement struct {
	CPNodes     []string         `json:"cpNodes"`
	LBNodes     []string         `json:"lbNodes"`
	WorkerNodes []string         `json:"workerNodes"`
	PerHostMiB  map[string]int   `json:"perHostMiB"`
	FreeMiB     map[string]int64 `json:"freeMiB"`
	Problems    []string         `json:"problems,omitempty"`
}

// HostReserveMiB stays free on every Proxmox host for the host itself.
const HostReserveMiB = 512

// Place spreads control planes so that no host holds a majority (when the
// hosts allow it), puts the two load balancers on different hosts and
// distributes workers by free memory. It reports hosts that would run out of RAM.
func Place(d Discovery, o PlanOptions) Placement {
	names, free := usableHosts(d, o.Hosts)
	p := Placement{PerHostMiB: map[string]int{}, FreeMiB: free}
	if len(names) == 0 {
		p.Problems = append(p.Problems, "Kein Proxmox-Node erreichbar.")
		return p
	}
	cps := max(1, 3-o.ExternalCPs)
	for i := 0; i < cps; i++ {
		p.CPNodes = append(p.CPNodes, names[i%len(names)])
		p.PerHostMiB[names[i%len(names)]] += o.CPMemMiB
	}
	// the second LB goes to the second host (it is the standby for host 1)
	for i := 0; i < max(1, o.LBCount); i++ {
		p.LBNodes = append(p.LBNodes, names[i%len(names)])
		p.PerHostMiB[names[i%len(names)]] += o.LBMemMiB
	}
	for i := 0; i < o.Workers; i++ {
		h := nextWorkerHost(names, p.WorkerNodes, free, p.PerHostMiB)
		p.WorkerNodes = append(p.WorkerNodes, h)
		p.PerHostMiB[h] += o.WorkerMemMiB
	}
	for _, h := range names {
		if int64(p.PerHostMiB[h]) > free[h] {
			p.Problems = append(p.Problems, fmt.Sprintf("%s: geplant %.1f GB, frei nur %.1f GB.", h, float64(p.PerHostMiB[h])/1024, float64(free[h])/1024))
		}
	}
	if len(names) == 1 && o.ExternalCPs == 0 {
		p.Problems = append(p.Problems, "Nur ein Proxmox-Host – fällt er aus, ist alles weg. Für Ausfallsicherheit mindestens zwei Hosts plus eine dritte Stimme.")
	}
	return p
}

// usableHosts returns the online hosts (optionally restricted), most free memory first.
func usableHosts(d Discovery, only []string) ([]string, map[string]int64) {
	want := map[string]bool{}
	for _, h := range only {
		want[strings.TrimSpace(h)] = true
	}
	free := map[string]int64{}
	var names []string
	for _, n := range d.Nodes {
		if n.Online && (len(want) == 0 || want[n.Name]) {
			names = append(names, n.Name)
			free[n.Name] = n.MemFreeMiB() - HostReserveMiB
		}
	}
	sort.SliceStable(names, func(i, j int) bool {
		if free[names[i]] != free[names[j]] {
			return free[names[i]] > free[names[j]]
		}
		return names[i] < names[j]
	})
	return names, free
}

// nextWorkerHost spreads workers evenly; ties go to the host with the most memory left.
func nextWorkerHost(names, placed []string, free map[string]int64, used map[string]int) string {
	best := names[0]
	for _, h := range names[1:] {
		ch, cb := countOf(placed, h), countOf(placed, best)
		if ch < cb || (ch == cb && free[h]-int64(used[h]) > free[best]-int64(used[best])) {
			best = h
		}
	}
	return best
}

func countOf(list []string, s string) int {
	n := 0
	for _, x := range list {
		if x == s {
			n++
		}
	}
	return n
}

// Members turns a placement into analysis members (names as proxkube creates them).
func Members(cluster string, p Placement, externalCPs []string, cpMem, workerMem, lbMem int) []Member {
	out := make([]Member, 0, len(p.LBNodes)+len(p.CPNodes)+len(externalCPs)+len(p.WorkerNodes))
	for i, h := range p.LBNodes {
		name := cluster + "-lb"
		if i > 0 {
			name = fmt.Sprintf("%s-lb-%d", cluster, i+1)
		}
		out = append(out, Member{Name: name, Role: RoleLB, Host: h, MemMiB: lbMem})
	}
	for i, h := range p.CPNodes {
		out = append(out, Member{Name: fmt.Sprintf("%s-cp-%d", cluster, i+1), Role: RoleCP, Host: h, MemMiB: cpMem})
	}
	for i, ip := range externalCPs {
		out = append(out, Member{Name: fmt.Sprintf("%s-ext-cp-%d", cluster, i+1), Role: RoleExtCP, Host: "extern " + strings.TrimSpace(ip)})
	}
	for i, h := range p.WorkerNodes {
		out = append(out, Member{Name: fmt.Sprintf("%s-worker-%d", cluster, i+1), Role: RoleWorker, Host: h, MemMiB: workerMem})
	}
	return out
}
