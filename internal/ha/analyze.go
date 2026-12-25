package ha

import (
	"fmt"
	"sort"
	"strings"
)

// Role of a cluster member.
const (
	RoleCP     = "cp"
	RoleExtCP  = "ext-cp" // control plane outside Proxmox (Raspberry Pi, mini PC)
	RoleWorker = "worker"
	RoleLB     = "lb"
)

// Member is one machine of the Kubernetes cluster and where it runs.
type Member struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Host   string `json:"host"` // Proxmox node, or the device address for external members
	MemMiB int    `json:"memMiB,omitempty"`
}

// Impact describes what a failure of one host means.
type Impact struct {
	Host        string   `json:"host"`
	Lost        []string `json:"lost"`
	EtcdLeft    int      `json:"etcdLeft"`
	EtcdTotal   int      `json:"etcdTotal"`
	APIOK       bool     `json:"apiOk"`
	AppsOK      bool     `json:"appsOk"`
	PVEQuorumOK bool     `json:"pveQuorumOk"`
	Verdict     string   `json:"verdict"` // ok | degraded | down
	Notes       []string `json:"notes,omitempty"`
}

// Report is the failure-domain analysis of a cluster.
type Report struct {
	Members   []Member `json:"members"`
	Hosts     []string `json:"hosts"`
	Impacts   []Impact `json:"impacts"`
	Tolerates bool     `json:"tolerates"` // survives the failure of any single host
	Summary   string   `json:"summary"`
	Advice    []string `json:"advice,omitempty"`
}

// Input for Analyze.
type Input struct {
	Members []Member
	// PVEVotes are the Proxmox nodes (one corosync vote each); QDevice adds one vote that no host failure takes away.
	PVEVotes []string
	QDevice  bool
	// LBEnabled: the API goes through the load balancer(s); without it the endpoint is cp-1.
	LBEnabled bool
	// CPSchedulable: apps may run on control planes (single node / no workers).
	CPSchedulable bool
	// LocalStorage: volumes live on one node (local-path); false with Longhorn/NFS/Ceph.
	LocalStorage bool
}

func quorum(n int) int { return n/2 + 1 }

// Analyze computes, for every host, what is left when it fails.
func Analyze(in Input) Report {
	hostSet := map[string]bool{}
	for _, m := range in.Members {
		hostSet[m.Host] = true
	}
	for _, n := range in.PVEVotes {
		hostSet[n] = true
	}
	hosts := make([]string, 0, len(hostSet))
	for h := range hostSet {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)

	rep := Report{Members: in.Members, Hosts: hosts, Tolerates: len(hosts) > 1}
	for _, h := range hosts {
		imp := impactOf(in, h)
		if imp.Verdict == "down" {
			rep.Tolerates = false
		}
		rep.Impacts = append(rep.Impacts, imp)
	}
	rep.Summary, rep.Advice = summarize(in, rep)
	return rep
}

// tally counts what a host failure leaves of each role.
type tally struct {
	cps, cpsLeft, lbs, lbsLeft, workers, workersLeft int
	cp1Alive                                         bool
	lost                                             []string
}

func countFor(in Input, host string) tally {
	var t tally
	for _, m := range in.Members {
		lost := m.Host == host
		if lost {
			t.lost = append(t.lost, m.Name)
		}
		left := 0
		if !lost {
			left = 1
		}
		switch m.Role {
		case RoleCP, RoleExtCP:
			t.cps++
			t.cpsLeft += left
			t.cp1Alive = t.cp1Alive || (!lost && strings.HasSuffix(m.Name, "-cp-1"))
		case RoleLB:
			t.lbs++
			t.lbsLeft += left
		case RoleWorker:
			t.workers++
			t.workersLeft += left
		}
	}
	return t
}

func impactOf(in Input, host string) Impact {
	t := countFor(in, host)
	imp := Impact{Host: host, Lost: t.lost, EtcdLeft: t.cpsLeft, EtcdTotal: t.cps}
	etcdOK := t.cps > 0 && t.cpsLeft >= quorum(t.cps)
	useLB := in.LBEnabled && t.lbs > 0
	endpointOK := t.cp1Alive
	if useLB {
		endpointOK = t.lbsLeft > 0
	}
	imp.APIOK = etcdOK && endpointOK
	imp.Notes = append(imp.Notes, apiNotes(t, etcdOK, endpointOK, useLB)...)

	// apps keep running where worker capacity is left
	capacity := t.workersLeft
	if t.workers == 0 || in.CPSchedulable {
		capacity += t.cpsLeft
	}
	imp.AppsOK = capacity > 0
	switch {
	case !imp.AppsOK:
		imp.Notes = append(imp.Notes, "No node left for apps.")
	case t.workersLeft < t.workers:
		imp.Notes = append(imp.Notes, fmt.Sprintf("%d of %d workers left – pods move (after about 5 minutes).", t.workersLeft, t.workers))
	}
	if in.LocalStorage && len(t.lost) > 0 {
		imp.Notes = append(imp.Notes, "Apps with local-path volumes on this host only start again when it is back (Longhorn replicates them).")
	}
	imp.PVEQuorumOK = pveQuorumAfter(in, host)
	if !imp.PVEQuorumOK {
		imp.Notes = append(imp.Notes, "Proxmox loses quorum: running VMs keep running, but nothing can be started or changed (a QDevice helps).")
	}
	switch {
	case !imp.APIOK || !imp.AppsOK:
		imp.Verdict = "down"
	case !imp.PVEQuorumOK || (in.LocalStorage && len(t.lost) > 0):
		imp.Verdict = "degraded" // runs, but with limits (see notes)
	default:
		imp.Verdict = "ok"
	}
	return imp
}

func apiNotes(t tally, etcdOK, endpointOK, useLB bool) []string {
	switch {
	case !etcdOK && t.cps > 0:
		return []string{fmt.Sprintf("etcd loses its majority (%d of %d left, %d needed) – control stops.", t.cpsLeft, t.cps, quorum(t.cps))}
	case !endpointOK && useLB:
		return []string{"No load balancer left – the API address is unreachable."}
	case !endpointOK:
		return []string{"The API address is cp-1 – without a load balancer it fails with it."}
	}
	return nil
}

// pveQuorumAfter: Proxmox keeps running VMs without quorum, but nothing can
// be started or changed. A QDevice adds one vote no host failure removes.
func pveQuorumAfter(in Input, host string) bool {
	n := len(in.PVEVotes)
	if n <= 1 {
		return true
	}
	votes := n
	if in.QDevice {
		votes++
	}
	left := votes
	for _, v := range in.PVEVotes {
		if v == host {
			left--
		}
	}
	return left >= quorum(votes)
}

func summarize(in Input, rep Report) (string, []string) {
	advice := adviceFor(in, rep)
	if rep.Tolerates {
		return "The cluster survives the failure of any single host.", advice
	}
	var bad []string
	for _, imp := range rep.Impacts {
		if imp.Verdict == "down" {
			bad = append(bad, imp.Host)
		}
	}
	if len(bad) == 0 {
		return "Not fault tolerant: there is only one host.", advice
	}
	return fmt.Sprintf("Not fault tolerant: a failure of %s brings the cluster down.", strings.Join(bad, ", ")), advice
}

func adviceFor(in Input, rep Report) []string {
	var advice []string
	cps := 0
	cpHosts := map[string]int{}
	for _, m := range in.Members {
		if m.Role == RoleCP || m.Role == RoleExtCP {
			cps++
			cpHosts[m.Host]++
		}
	}
	if cps < 3 {
		advice = append(advice, "For fault tolerance etcd needs 3 control planes (an odd number).")
	}
	hosts := make([]string, 0, len(cpHosts))
	for h := range cpHosts {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	for _, h := range hosts {
		if n := cpHosts[h]; cps >= 3 && n >= quorum(cps) {
			advice = append(advice, fmt.Sprintf("%s holds %d of %d control planes – if it fails, the majority is gone. Put one control plane on a third machine (e.g. a Raspberry Pi).", h, n, cps))
		}
	}
	if !in.LBEnabled && cps > 1 {
		advice = append(advice, "Enable the load balancer (LB_ENABLED, LB_COUNT=2) – otherwise the API depends on cp-1.")
	}
	if len(in.PVEVotes) == 2 && !in.QDevice {
		advice = append(advice, "Two Proxmox hosts without QDevice: if one fails, Proxmox loses quorum. A QDevice (Pi/mini PC) gives the third vote.")
	}
	if in.LocalStorage && rep.Tolerates {
		advice = append(advice, "Data lives on local-path (bound to one host) – enable Longhorn with 2–3 replicas so apps with data can move too.")
	}
	return advice
}
