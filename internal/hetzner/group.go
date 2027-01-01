package hetzner

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Limits of a cluster over several servers: two cannot outvote each other, and
// the address range of the servers ends after eight.
const (
	MinGroup = 3
	MaxGroup = 8
)

// The servers' addresses in the private network. They form a range without the
// gateway: Proxmox refuses to migrate when a server has two addresses in the
// migration network.
const (
	groupNet     = "10.10.10."
	groupGateway = groupNet + "1"
	groupFirst   = 8
	groupRange   = groupNet + "8/29"
)

// Group turns several servers into one Proxmox cluster.
type Group struct {
	Client  *Client
	Cluster string
	Members []*Member
	Log     func(string)
	Emit    func(Event)
	Wait    func(context.Context, time.Duration) error
}

// Member is one server of a Group.
type Member struct {
	*Provisioner
	Request Request

	srv             Server
	address         string // in the private network
	hostKey, pubKey string
}

// NodeName is the Proxmox name of the i-th server.
func NodeName(i int) string { return fmt.Sprintf("%s%d", nodeName, i+1) }

// KeepNames puts servers that are Proxmox nodes already ("pve2") at the place of
// their name, which Proxmox cannot change any more. The others fill the gaps in
// the order they were chosen. names[i] is empty for a server without Proxmox.
func KeepNames(reqs []Request, names []string) []Request {
	out, taken := make([]Request, len(reqs)), make([]bool, len(reqs))
	var rest []Request
	for i, r := range reqs {
		at := -1
		for k := range reqs {
			if names[i] == NodeName(k) && !taken[k] {
				at = k
			}
		}
		if at < 0 {
			rest = append(rest, r)
			continue
		}
		out[at], taken[at] = r, true
	}
	for k := range out {
		if !taken[k] {
			out[k], rest = rest[0], rest[1:]
		}
	}
	return out
}

func (g *Group) logf(format string, a ...any) { g.Log(fmt.Sprintf(format, a...)) }

func (g *Group) emit(id string) {
	if g.Emit != nil {
		g.Emit(Event{T: "server", ID: id})
	}
}

// each runs f for all members at once and collects every error.
func (g *Group) each(f func(i int, m *Member) error) error {
	errs := make([]error, len(g.Members))
	var wg sync.WaitGroup
	for i, m := range g.Members {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f(i, m); err != nil {
				errs[i] = fmt.Errorf("%s (#%d): %w", NodeName(i), m.Request.Server, err)
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Run sets up all servers and joins them. Like Provisioner.Run it can be
// repeated after an interruption.
func (g *Group) Run(ctx context.Context) ([]Host, error) {
	if err := g.check(ctx); err != nil {
		return nil, err
	}
	// Once for all: the servers would otherwise register the same key at the same time.
	if _, err := g.Client.EnsureKey(ctx, g.Members[0].PublicKey); err != nil {
		return nil, err
	}
	g.logf("setting up %d servers at the same time", len(g.Members))
	if err := g.each(func(_ int, m *Member) (err error) {
		m.srv, err = m.prepare(ctx, m.Request)
		return err
	}); err != nil {
		return nil, err
	}
	if err := g.connect(ctx); err != nil {
		return nil, err
	}
	if err := g.join(ctx); err != nil {
		return nil, err
	}
	return g.finish(ctx)
}

// check finds out what would fail later, before anything is erased.
func (g *Group) check(ctx context.Context) error {
	if n := len(g.Members); n < MinGroup || n > MaxGroup {
		return fmt.Errorf("a highly available cluster needs %d to %d servers, not %d", MinGroup, MaxGroup, n)
	}
	seen, site := map[int]bool{}, ""
	for i, m := range g.Members {
		if seen[m.Request.Server] {
			return fmt.Errorf("server %d is listed twice", m.Request.Server)
		}
		seen[m.Request.Server] = true
		srv, err := g.Client.Server(ctx, m.Request.Server)
		if err != nil {
			return err
		}
		if err := srv.usable(); err != nil {
			return err
		}
		if i == 0 {
			site = Site(srv.DC)
		} else if Site(srv.DC) != site {
			return fmt.Errorf("server %d is in %s, the first one in %s – the cluster needs short ways, so all servers must be at one location", srv.Number, Site(srv.DC), site)
		}
		m.address = fmt.Sprintf("%s%d", groupNet, groupFirst+i)
		m.Request.Node, m.Request.Cluster = NodeName(i), g.Cluster
	}
	return nil
}

// Site is the location of a data center: "FSN1-DC5" → "FSN".
func Site(dc string) string {
	return strings.TrimRight(strings.SplitN(strings.ToUpper(strings.TrimSpace(dc)), "-", 2)[0], "0123456789")
}

var pubKeyLine = regexp.MustCompile(`(?m)^PK_PUBKEY (ssh-rsa [A-Za-z0-9+/=]+)\s*$`)

// connect puts all servers into one private network.
func (g *Group) connect(ctx context.Context) error {
	g.emit("network")
	g.logf("connecting the servers through a private network (Hetzner vSwitch, free of charge)")
	numbers := make([]int, len(g.Members))
	for i, m := range g.Members {
		numbers[i] = m.Request.Server
	}
	v, err := g.Client.EnsureVSwitch(ctx, "proxkube-"+g.Cluster, numbers, g.Members[0].sleep)
	if err != nil {
		return err
	}
	g.logf("  vSwitch %q with VLAN %d is ready", v.Name, v.VLAN)
	if err := g.each(func(i int, m *Member) error {
		out, err := m.runJob(ctx, "private-net", script("private-net", map[string]string{
			"VLAN": fmt.Sprint(v.VLAN), "ADDRESS": m.address, "GATEWAY": groupGateway,
			"PEERS_PUBLIC": g.others(i, func(o *Member) string { return o.srv.IP }),
		}), 15*time.Minute)
		if err != nil {
			return err
		}
		host, pub := hostKeyLine.FindStringSubmatch(out), pubKeyLine.FindStringSubmatch(out)
		if host == nil || pub == nil {
			return errors.New("the server did not report its keys")
		}
		m.hostKey, m.pubKey = host[1], pub[1]
		return nil
	}); err != nil {
		return err
	}
	return g.each(func(i int, m *Member) error {
		_, err := m.runJob(ctx, "wait-peers", script("wait-peers", map[string]string{
			"PEERS_PRIVATE": g.others(i, func(o *Member) string { return o.address }),
		}), 15*time.Minute)
		return err
	})
}

func (g *Group) others(self int, what func(*Member) string) string {
	var out []string
	for i, m := range g.Members {
		if i != self {
			out = append(out, what(m))
		}
	}
	return strings.Join(out, " ")
}

// proxmoxName shortens the cluster name to what Proxmox allows (15 characters).
func proxmoxName(s string) string { return strings.TrimRight(s[:min(len(s), 15)], "-") }

func (g *Group) join(ctx context.Context) error {
	g.emit("cluster")
	g.logf("joining the servers to one Proxmox cluster")
	first := g.Members[0]
	keys := make([]string, 0, len(g.Members))
	for _, m := range g.Members[1:] {
		keys = append(keys, m.pubKey)
	}
	values := func(m *Member) map[string]string {
		return map[string]string{
			"NAME": proxmoxName(g.Cluster), "ADDRESS": m.address, "PUBLIC": m.srv.IP, "HOST_NET": groupRange,
			"KEYS": strings.Join(keys, "\n"), "FIRST": first.address, "FIRST_KEY": first.hostKey,
		}
	}
	if _, err := first.runJob(ctx, "cluster-create", script("cluster-create", values(first)), 15*time.Minute); err != nil {
		return err
	}
	for i, m := range g.Members[1:] { // one after the other: every join changes the votes
		if _, err := m.runJob(ctx, "cluster-join", script("cluster-join", values(m)), 20*time.Minute); err != nil {
			return fmt.Errorf("%s: %w", NodeName(i+1), err)
		}
		g.logf("  %s has joined", NodeName(i+1))
	}
	return nil
}

// finish reads the hosts only now: joining gives every server a new certificate.
// The API token is valid in the whole cluster, so only the first server creates one.
func (g *Group) finish(ctx context.Context) ([]Host, error) {
	g.emit("token")
	hosts := make([]Host, len(g.Members))
	err := g.each(func(i int, m *Member) (err error) {
		if i == 0 {
			hosts[i], err = m.finish(ctx, m.srv, g.Cluster)
		} else {
			hosts[i], err = m.readHost(ctx, m.srv)
		}
		return err
	})
	return hosts, err
}

// PlanGroupSizes is the VM plan over several servers: each carries one worker,
// the first three a control plane and the first two a load balancer (512 MB).
// The smallest server sets the size, so that any VM fits anywhere.
func PlanGroupSizes(hosts []Host) Sizes {
	s := Sizes{CPCores: 2, CPMemory: 4096, Workers: len(hosts)}
	for i, h := range hosts {
		free := (h.RAMMiB*97/100 - 4096 - s.CPMemory - 512) / 512 * 512
		cores, disk := max(2, min(h.Cores, 16)), max(50, min(h.PoolGB*8/10-70, 1000))
		if i == 0 {
			s.WorkerMemory, s.WorkerCores, s.WorkerDiskGB = free, cores, disk
		}
		s.WorkerMemory, s.WorkerCores, s.WorkerDiskGB = min(s.WorkerMemory, free), min(s.WorkerCores, cores), min(s.WorkerDiskGB, disk)
	}
	s.WorkerMemory = max(4096, min(s.WorkerMemory, 128*1024))
	return s
}
