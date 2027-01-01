package main

// hetzner_group.go — one highly available cluster over several Hetzner servers.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/hetzner"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
)

// orderGroup orders several servers after one confirmation of the total price.
func (h *hetznerCLI) orderGroup(ctx context.Context, r hetzner.OrderRequest) error {
	products := installpkg.ParseCSV(r.Product)
	for name, to := range map[string]*float64{"--price": &r.Monthly, "--setup-price": &r.Setup, "--hourly-price": &r.Hourly, "--cancel-after": &r.KeepHours} {
		var err error
		if *to, err = h.number(name); err != nil {
			return err
		}
	}
	if r.Confirm == "" {
		if err := h.askForGroup(ctx, &r, products); err != nil {
			return err
		}
	}
	var err error
	if _, r.PublicKey, err = h.sshKey(ctx); err != nil {
		return err
	}
	list, err := h.orders.PlaceGroup(ctx, r, products)
	if h.json {
		if err != nil && len(list) == 0 {
			return err
		}
		// Some may be bought although another one failed: the caller has to see both.
		res := struct {
			Orders []hetzner.Record `json:"orders"`
			Error  string           `json:"error,omitempty"`
		}{Orders: list}
		if err != nil {
			res.Error = err.Error()
		}
		return printJSON(res)
	}
	ids := make([]string, len(list))
	for i, rec := range list {
		ids[i] = rec.Transaction
		if r.Test {
			fmt.Printf("Test order accepted (%s)\n", rec.Name)
		} else {
			fmt.Printf("Ordered: %s for %.2f per month, order %s (%s)\n", rec.Name, rec.Monthly, rec.Transaction, rec.Status)
		}
	}
	if err != nil {
		return err
	}
	if r.Test {
		fmt.Println("Nothing was bought. Order for real with --buy.")
		return nil
	}
	if r.KeepHours > 0 {
		fmt.Printf("They are to be cancelled %g hours after the delivery. This needs a scheduler on this computer, e.g. in crontab:\n  */10 * * * * proxkube --config %s hetzner cancel-due\n", r.KeepHours, h.cfgPath)
	}
	fmt.Printf("Next: proxkube hetzner setup --orders %s --install\n", strings.Join(ids, ","))
	return nil
}

func (h *hetznerCLI) askForGroup(ctx context.Context, r *hetzner.OrderRequest, products []string) error {
	if !stdinIsTerminal() {
		return errors.New("--confirm <total monthly price>, --price and --setup-price (totals) are required")
	}
	t, err := h.orders.Total(ctx, r.Market, products, r.Location)
	if err != nil {
		return err
	}
	for _, o := range t.Offers {
		fmt.Printf("%-24s %-9s %s, %d GB RAM  %8.2f per month, setup %.2f\n", o.Confirm, o.Location, o.CPU, o.RAMGB, o.Monthly, o.Setup)
	}
	fmt.Printf("%d servers together: %.2f %s per month (%.4f per hour), %.2f setup fee, incl. VAT\n", len(t.Offers), t.Monthly, t.Currency, t.Hourly, t.Setup)
	if r.Test {
		fmt.Println("  TEST: the orders are only checked, nothing is bought.")
	} else {
		fmt.Println("  THESE ARE REAL ORDERS WITH COSTS. The servers keep costing money until you cancel them in Robot.")
	}
	r.Monthly, r.Setup, r.Hourly = t.Monthly, t.Setup, t.Hourly
	if r.Confirm = ask(fmt.Sprintf("Type the total price per month (%s) to confirm: ", t.Confirm)); r.Confirm == "" {
		return errors.New("aborted, nothing was ordered")
	}
	return nil
}

// groupRequests resolves --orders (waiting for all deliveries) or --servers.
func (h *hetznerCLI) groupRequests(ctx context.Context) (reqs []hetzner.Request, orders []string, err error) {
	orders = installpkg.ParseCSV(h.flag("--orders"))
	for _, id := range orders {
		rec, err := h.waitForDelivery(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		reqs = append(reqs, hetzner.Request{Server: rec.Server, Fresh: !rec.Provisioned})
	}
	for _, s := range installpkg.ParseCSV(h.flag("--servers")) {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return nil, nil, fmt.Errorf("--servers: %q is not a server number", s)
		}
		reqs = append(reqs, hetzner.Request{Server: n})
	}
	return reqs, orders, nil
}

func (h *hetznerCLI) setupGroup(ctx context.Context) error {
	name := h.clusterName()
	if !clusterName.MatchString(name) {
		return fmt.Errorf("cluster name %q: only lower-case letters, digits and -", name)
	}
	reqs, orders, err := h.groupRequests(ctx)
	if err != nil {
		return err
	}
	key, pub, err := h.sshKey(ctx)
	if err != nil {
		return err
	}
	if reqs, err = h.keepNames(ctx, reqs, key); err != nil {
		return err
	}
	g, remotes, err := h.newGroup(ctx, name, reqs, key, pub)
	if err != nil {
		return err
	}
	hosts, err := g.Run(ctx)
	if err != nil {
		return err
	}
	for _, id := range orders {
		if err := h.orders.MarkProvisioned(id); err != nil {
			return err
		}
	}
	for _, r := range remotes {
		if err := r.TrustLocally(ctx); err != nil {
			return err
		}
	}
	if err := h.writeGroupConfig(name, reqs, hosts, key); err != nil {
		return err
	}
	emitServer(hetzner.Event{T: "server", ID: "ready"})
	fmt.Printf("✓ Proxmox cluster with %d servers is ready, config written to %s\n", len(hosts), h.cfgPath)
	fmt.Println("  The servers cost money until you cancel them in Robot – deleting the cluster does not do that.")
	return h.install()
}

// keepNames makes the order in which the servers were chosen irrelevant when
// they belong to a cluster already.
func (h *hetznerCLI) keepNames(ctx context.Context, reqs []hetzner.Request, key string) ([]hetzner.Request, error) {
	if hasFlag(h.args, "--reinstall") {
		return reqs, nil
	}
	names := make([]string, len(reqs))
	var wg sync.WaitGroup
	for i, r := range reqs {
		if r.Fresh {
			continue
		}
		srv, err := h.client.Server(ctx, r.Server)
		if err != nil {
			return nil, err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			names[i] = (&hetzner.Provisioner{Client: h.client, Remote: remoteFor(srv, key)}).InstalledAs(ctx)
		}()
	}
	wg.Wait()
	return hetzner.KeepNames(reqs, names), nil
}

// newGroup prepares the servers for a joint setup.
func (h *hetznerCLI) newGroup(ctx context.Context, name string, reqs []hetzner.Request, key, pub string) (*hetzner.Group, []*hetzner.SSH, error) {
	var mu sync.Mutex
	log := func(s string) { mu.Lock(); defer mu.Unlock(); fmt.Println(s) }
	emit := func(ev hetzner.Event) { mu.Lock(); defer mu.Unlock(); emitServer(ev) }

	confirmed := map[string]bool{}
	for _, ip := range installpkg.ParseCSV(h.flag("--confirm")) {
		confirmed[ip] = true
	}
	g := &hetzner.Group{Client: h.client, Cluster: name, Log: log, Emit: emit}
	remotes := make([]*hetzner.SSH, len(reqs))
	for i, req := range reqs {
		srv, err := h.client.Server(ctx, req.Server)
		if err != nil {
			return nil, nil, err
		}
		if i == 0 {
			if err := h.checkConfigTarget(srv.IP); err != nil {
				return nil, nil, err
			}
		}
		if confirmed[srv.IP] {
			req.Confirm = srv.IP
		}
		req.Reinstall = hasFlag(h.args, "--reinstall")
		node := hetzner.NodeName(i)
		remotes[i] = remoteFor(srv, key)
		g.Members = append(g.Members, &hetzner.Member{Request: req, Provisioner: &hetzner.Provisioner{
			Client: h.client, Remote: remotes[i], PublicKey: pub, Emit: emit,
			Log: func(s string) { log("[" + node + "] " + s) },
		}})
	}
	return g, remotes, nil
}

// groupValues is the cluster config for several servers.
func groupValues(name string, reqs []hetzner.Request, hosts []hetzner.Host, key string, replicated bool) map[string]string {
	n := len(hosts)
	refs, pins, nodes, numbers := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	for i, x := range hosts {
		refs[i], pins[i], nodes[i], numbers[i] = x.Node+"="+x.IP, x.TLSPin, x.Node, strconv.Itoa(reqs[i].Server)
	}
	first := hosts[0]
	v := map[string]string{
		"CLUSTER_NAME": name, "DEPLOY_TARGET": "hetzner",
		"PROXMOX_HOST": first.IP, "PROXMOX_USER": "root", "PROXMOX_SSH_KEY": key, "TEMPLATE_SSH_KEY_FILE": key + ".pub",
		"PROXMOX_NODE": first.Node, "PROXMOX_NODES": strings.Join(nodes, ","), "PROXMOX_STORAGE": "local-lvm", "PROXMOX_BRIDGE": "vmbr1",
		"PROXMOX_API_TOKEN_ID": first.TokenID, "PROXMOX_API_TOKEN_SECRET": first.TokenSecret,
		"PROXMOX_API_INSECURE_TLS": "false", "PROXMOX_API_TLS_SHA256": strings.Join(pins, ","),
		"HETZNER_PUBLIC_IP": first.IP, "HETZNER_HOSTS": strings.Join(refs, ","), "HETZNER_SERVER_NUMBER": strings.Join(numbers, ","),
		"CP_COUNT": "3", "CP_VMID_START": "200", "CP_IP_START": "10.10.10.200", "CP_PVE_NODES": strings.Join(nodes[:3], ","),
		"WORKER_VMID_START": "210", "WORKER_IP_START": "10.10.10.210", "WORKER_PVE_NODES": strings.Join(nodes, ","),
		"LB_ENABLED": "true", "LB_COUNT": "2", "LB_VIP": "10.10.10.198", "LB_IP": "10.10.10.197", "LB2_IP": "10.10.10.196",
		"LB_VMID": "191", "LB2_VMID": "190", "LB_MEMORY": "512", "LB_CORES": "1", "LB_PVE_NODES": strings.Join(nodes[:2], ","),
		"TRAEFIK_REPLICAS": "2",
	}
	if replicated {
		v["ADDON_LONGHORN"], v["LONGHORN_REPLICA_COUNT"], v["ADDON_LOCAL_PATH"] = "true", "3", "false"
	}
	return v
}

func (h *hetznerCLI) writeGroupConfig(name string, reqs []hetzner.Request, hosts []hetzner.Host, key string) error {
	if len(h.env) == 0 {
		if err := core.CreateConfigFromExample(h.cfgPath, false); err != nil {
			return err
		}
	}
	v := groupValues(name, reqs, hosts, key, hasFlag(h.args, "--replicated-storage"))
	if h.env["HETZNER_HOSTS"] != v["HETZNER_HOSTS"] { // first time: suggest sizes, later keep what the user changed
		s := hetzner.PlanGroupSizes(hosts)
		for k, n := range map[string]int{"CP_CORES": s.CPCores, "CP_MEMORY": s.CPMemory, "WORKER_COUNT": s.Workers, "WORKER_CORES": s.WorkerCores, "WORKER_MEMORY": s.WorkerMemory} {
			v[k] = strconv.Itoa(n)
		}
		v["WORKER_DISK"] = fmt.Sprintf("%dG", s.WorkerDiskGB)
		fmt.Printf("  plan: 3 control planes with %d GB, 2 load balancers, %d workers with %d GB RAM and %d GB disk each\n", s.CPMemory/1024, s.Workers, s.WorkerMemory/1024, s.WorkerDiskGB)
	} else {
		delete(v, "WORKER_PVE_NODES")
	}
	b, err := core.ReadConfigFile(h.cfgPath)
	if err != nil {
		return err
	}
	return core.WriteConfigFile(h.cfgPath, []byte(core.SetEnvValues(string(b), v)))
}

var kubeconfigServer = regexp.MustCompile(`(server:\s*https://)([^:\s]+)(:6443)`)

// hostAnswers reports whether the Proxmox API of a server accepts connections.
func hostAnswers(ip string) bool {
	for range 2 {
		c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, "8006"), 3*time.Second)
		if err == nil {
			_ = c.Close()
			return true
		}
	}
	return false
}

// useLivingHost switches to another server of the cluster when the first one is
// down: for this run, and for kubectl by changing the local kubeconfig.
func useLivingHost(cfg runtimeConfig, alive func(ip string) bool) runtimeConfig {
	hosts := cfg.HetznerHosts()
	if len(hosts) < 2 || alive(cfg.ProxmoxHost) {
		return cfg
	}
	for _, x := range hosts {
		if x.IP == cfg.ProxmoxHost || !alive(x.IP) {
			continue
		}
		fmt.Fprintf(os.Stderr, "  warn: %s does not answer – using %s (%s)\n", cfg.ProxmoxHost, x.Node, x.IP)
		node := cfg.ProxmoxNode // the VM template stays where it is
		cfg = cfg.OnHost(x)
		cfg.ProxmoxNode = node
		path := core.ExpandHome(strings.TrimSpace(cfg.KubeconfigPath))
		if raw, err := os.ReadFile(path); err == nil {
			if m := kubeconfigServer.FindSubmatch(raw); m != nil && string(m[2]) != x.IP && !alive(string(m[2])) {
				_ = os.WriteFile(path, kubeconfigServer.ReplaceAll(raw, []byte("${1}"+x.IP+"${3}")), 0o600)
			}
		}
		return cfg
	}
	return cfg
}
