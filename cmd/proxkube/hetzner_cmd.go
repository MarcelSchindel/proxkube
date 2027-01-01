package main

// hetzner_cmd.go — `proxkube hetzner …`: rent a server and turn it into a Proxmox host.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/hetzner"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
)

const hetznerUsage = `usage:
  proxkube hetzner servers [--json]
  proxkube hetzner details --server <number> [--json]   hardware, network cards, addresses
  proxkube hetzner setup  --server <number> | --order <id>  [--name <cluster>] [--confirm <ip>] [--reinstall] [--install]
  proxkube hetzner setup  --servers <n1,n2,n3> | --orders <id1,id2,id3>  [--confirm <ip1,ip2,ip3>] …
                          one highly available cluster over 3 to 8 servers at one location
  proxkube hetzner offers [--auction] [--min-ram GB] [--max-hourly EUR] [--max-price EUR] [--ssd] [--no-setup-fee] [--country DE|FI] [--limit N] [--json]
  proxkube hetzner order  --product <id> [--auction] [--location FSN1] [--buy] [--another] [--cancel-after HOURS] [--json]
                          several servers with one confirmation: --product <id1,id2,id3>
                          without --buy the order is only a test and costs nothing
  proxkube hetzner orders [--json]
  proxkube hetzner costs  [--json]
  proxkube hetzner cancel --order <id> --after HOURS | --keep      plan the cancellation / withdraw the plan
  proxkube hetzner cancel --server <number> --now --confirm <ip>   cancel immediately, all data is lost
  proxkube hetzner cancel-due                                      carry out planned cancellations (run it from cron)
  proxkube hetzner wait   --order <id>

Login: HETZNER_ROBOT_USER and HETZNER_ROBOT_PASSWORD (environment or config), created in
Robot → Settings → Web service and app settings`

type hetznerCLI struct {
	args    []string
	cfgPath string
	env     map[string]string // cluster config, when there is one
	client  *hetzner.Client
	orders  *hetzner.Orders
	json    bool

	waitSince time.Time
}

func runHetznerCLI(cfgPath string, args []string) error {
	rest := collectCommandArgs(args, "hetzner")
	if len(rest) == 0 {
		return errors.New(hetznerUsage)
	}
	h := &hetznerCLI{args: rest, cfgPath: cfgPath, json: hasFlag(rest, "--json"), env: map[string]string{}}
	if h.cfgPath == "" {
		h.cfgPath = core.DefaultConfigPath()
	}
	if env, err := core.ParseEnvFile(h.cfgPath); err == nil {
		h.env = env
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	run, ok := map[string]func(context.Context) error{
		"servers": h.servers, "setup": h.setup, "offers": h.offers, "order": h.order, "orders": h.listOrders, "wait": h.wait, "costs": h.costs, "details": h.details,
		"cancel": h.cancel, "cancel-due": h.cancelDue,
	}[rest[0]]
	if !ok {
		return errors.New(hetznerUsage)
	}
	var err error
	h.client, err = hetzner.NewClient(os.Getenv("HETZNER_ROBOT_URL"), h.setting("HETZNER_ROBOT_USER"), h.setting("HETZNER_ROBOT_PASSWORD"))
	if err != nil {
		return err
	}
	h.orders = &hetzner.Orders{Client: h.client, Path: hetzner.DefaultLedgerPath()}
	return run(context.Background())
}

func (h *hetznerCLI) setting(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return h.env[key]
}

func (h *hetznerCLI) flag(name string) string { return flagString(h.args, name) }

func (h *hetznerCLI) number(name string) (float64, error) {
	s := h.flag(name)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("%s: %q is not a number", name, s)
	}
	return v, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (h *hetznerCLI) servers(ctx context.Context) error {
	list, err := h.client.Servers(ctx)
	if err != nil {
		return err
	}
	if h.json {
		if list == nil {
			list = []hetzner.Server{}
		}
		return printJSON(list)
	}
	if len(list) == 0 {
		fmt.Println("No dedicated servers in this account.")
	}
	for _, s := range list {
		note := s.Status
		if s.Cancelled {
			note += ", cancelled, paid until " + s.PaidUntil
		}
		fmt.Printf("%-9d %-16s %-18s %-10s %-24s %s\n", s.Number, s.IP, s.Product, s.DC, s.Name, note)
	}
	return nil
}

func (h *hetznerCLI) offers(ctx context.Context) error {
	market := hasFlag(h.args, "--auction")
	list, err := h.client.Offers(ctx, market)
	if err != nil {
		return err
	}
	f := hetzner.Filter{SSD: hasFlag(h.args, "--ssd"), NoSetupFee: hasFlag(h.args, "--no-setup-fee"), Country: h.flag("--country")}
	var limit float64
	for name, to := range map[string]*float64{"--min-ram": &f.MinRAM, "--max-price": &f.MaxPrice, "--max-hourly": &f.MaxHourly, "--limit": &limit} {
		if *to, err = h.number(name); err != nil {
			return err
		}
	}
	f.Limit = int(limit)
	out := f.Apply(list)
	if h.json {
		return printJSON(out)
	}
	fmt.Println("Prices incl. VAT and IPv4 address, as Robot reports them for your account.")
	for _, o := range out {
		fmt.Printf("%-10s %.4f/h  %8.2f/month %s  setup %7.2f  %4d GB RAM  %-9s %s, %s\n", o.ID, o.Hourly, o.Monthly, o.Currency, o.Setup, o.RAMGB, o.Location, o.CPU, o.Drives)
	}
	if len(out) == 0 {
		fmt.Println("Nothing matches.")
	}
	return nil
}

// order sends a test order unless --buy is given.
func (h *hetznerCLI) order(ctx context.Context) error {
	r := hetzner.OrderRequest{
		Market: hasFlag(h.args, "--auction"), Product: h.flag("--product"), Location: h.flag("--location"),
		Confirm: h.flag("--confirm"), Test: !hasFlag(h.args, "--buy"), Another: hasFlag(h.args, "--another"),
	}
	if r.Product == "" {
		return errors.New(hetznerUsage)
	}
	if strings.Contains(r.Product, ",") {
		return h.orderGroup(ctx, r)
	}
	var err error
	if r.Monthly, err = h.number("--price"); err != nil {
		return err
	}
	if r.Setup, err = h.number("--setup-price"); err != nil {
		return err
	}
	if r.KeepHours, err = h.number("--cancel-after"); err != nil {
		return err
	}
	if r.Hourly, err = h.number("--hourly-price"); err != nil {
		return err
	}
	if r.Confirm == "" {
		if err := h.askForOrder(ctx, &r); err != nil {
			return err
		}
	}
	_, r.PublicKey, err = h.sshKey(ctx)
	if err != nil {
		return err
	}
	rec, err := h.orders.Place(ctx, r)
	if err != nil {
		return err
	}
	if h.json {
		return printJSON(rec)
	}
	if r.Test {
		fmt.Printf("Test order accepted (%s). Nothing was bought. Order for real with --buy.\n", rec.Name)
		return nil
	}
	fmt.Printf("Ordered: %s for %.2f per month, order %s (%s)\n", rec.Name, rec.Monthly, rec.Transaction, rec.Status)
	if rec.KeepHours > 0 {
		fmt.Printf("It is to be cancelled %g hours after the delivery. This needs a scheduler on this computer, e.g. in crontab:\n  */10 * * * * proxkube --config %s hetzner cancel-due\n", rec.KeepHours, h.cfgPath)
	}
	fmt.Printf("Next: proxkube hetzner setup --order %s --install\n", rec.Transaction)
	return nil
}

// askForOrder shows the price and lets the user type the server name.
func (h *hetznerCLI) askForOrder(ctx context.Context, r *hetzner.OrderRequest) error {
	if !stdinIsTerminal() {
		return fmt.Errorf("--confirm <server name or auction number>, --price and --setup-price are required")
	}
	o, err := h.client.Offer(ctx, r.Market, r.Product, r.Location)
	if err != nil {
		return err
	}
	fmt.Printf("%s in %s – %s, %d GB RAM\n", o.Name, o.Location, o.CPU, o.RAMGB)
	fmt.Printf("  %.2f %s per month (incl. %.2f for the IPv4 address), %.2f setup fee, incl. VAT\n", o.Monthly, o.Currency, o.IPv4Monthly, o.Setup)
	if r.Test {
		fmt.Println("  TEST: the order is only checked, nothing is bought.")
	} else {
		fmt.Println("  THIS IS A REAL ORDER WITH COSTS. The server keeps costing money until you cancel it in Robot.")
	}
	if o.Hourly > 0 {
		fmt.Printf("  %.4f %s per hour, drives: %s\n", o.Hourly, o.Currency, o.Drives)
	}
	r.Monthly, r.Setup, r.Hourly = o.Monthly, o.Setup, o.Hourly
	r.Confirm = ask(fmt.Sprintf("Type %s to confirm: ", o.Confirm))
	if r.Confirm == "" {
		return fmt.Errorf("aborted, nothing was ordered")
	}
	return nil
}

func (h *hetznerCLI) listOrders(ctx context.Context) error {
	list, err := h.orders.Refresh(ctx)
	if err != nil {
		return err
	}
	if h.json {
		if list == nil {
			list = []hetzner.Record{}
		}
		return printJSON(list)
	}
	if len(list) == 0 {
		fmt.Println("No orders from this computer.")
	}
	for _, r := range list {
		fmt.Printf("%s  %-20s %-22s %-11s %-10s", r.Time.Local().Format("2006-01-02 15:04"), r.Name, r.Transaction, r.State, r.Status)
		if r.Server > 0 {
			fmt.Printf("  server %d (%s)", r.Server, r.IP)
		}
		fmt.Println()
	}
	return nil
}

func (h *hetznerCLI) costs(ctx context.Context) error {
	list, err := h.orders.Costs(ctx)
	if err != nil {
		return err
	}
	if h.json {
		return printJSON(list)
	}
	fmt.Println("Estimated from the agreed prices and the time since the order; the invoice is what counts.")
	for _, c := range list {
		switch {
		case !c.Known:
			fmt.Printf("%-9d %-28s price unknown (not ordered through proxkube)\n", c.Server, c.Name)
		case c.End != nil:
			fmt.Printf("%-9d %-28s ended, %.2f %s in total\n", c.Server, c.Name, c.Total, c.Currency)
		default:
			fmt.Printf("%-9d %-28s %.4f/h, this month %.2f of at most %.2f %s, %.2f in total\n", c.Server, c.Name, c.Hourly, c.Month, c.Monthly, c.Currency, c.Total)
		}
	}
	if len(list) == 0 {
		fmt.Println("No servers, no costs.")
	}
	return nil
}

func remoteFor(srv hetzner.Server, key string) *hetzner.SSH {
	return &hetzner.SSH{
		Host: srv.IP, Key: key,
		KnownHosts: filepath.Join(filepath.Dir(hetzner.DefaultLedgerPath()), fmt.Sprintf("hetzner-%d.known_hosts", srv.Number)),
	}
}

func (h *hetznerCLI) details(ctx context.Context) error {
	n, err := strconv.Atoi(h.flag("--server"))
	if err != nil || n <= 0 {
		return errors.New(hetznerUsage)
	}
	srv, err := h.client.Server(ctx, n)
	if err != nil {
		return err
	}
	key, _, err := h.sshKey(ctx)
	if err != nil {
		return err
	}
	var remote hetzner.Remote
	if ssh := remoteFor(srv, key); ssh.Known() {
		remote = ssh
	}
	d, err := h.client.Details(ctx, n, remote)
	if err != nil {
		return err
	}
	if h.json {
		return printJSON(d)
	}
	printDetails(d)
	return nil
}

func printDetails(d hetzner.Details) {
	fmt.Printf("%s #%d, %s\n  IPv4 %s\n  IPv6 %s\n", d.Name, d.Server, d.Location, strings.Join(d.IPv4, ", "), strings.Join(d.IPv6, ", "))
	m := d.Machine
	if m == nil {
		fmt.Println("  " + d.Problem)
		return
	}
	fmt.Printf("  %s, %d threads, %d GB RAM\n  %s, kernel %s", m.CPU, m.Threads, m.RAMGB, m.OS, m.Kernel)
	if m.Proxmox != "" {
		fmt.Printf(", Proxmox VE %s", m.Proxmox)
	}
	fmt.Println()
	for _, x := range m.Disks {
		fmt.Printf("  %-8s %s %d GB %s\n", x.Name, x.Kind, x.GB, x.Model)
	}
	for _, r := range m.RAID {
		fmt.Printf("  %-8s %s healthy=%v syncing=%v\n", r.Name, r.Level, r.Healthy, r.Syncing)
	}
	for _, x := range m.NICs {
		fmt.Printf("  %-8s up=%v %d Mbit/s %s %s %s\n", x.Name, x.Up, x.Mbit, x.MAC, strings.Join(x.Addresses, " "), x.Model)
	}
}

func (h *hetznerCLI) cancel(ctx context.Context) error {
	if hasFlag(h.args, "--now") {
		n, err := strconv.Atoi(h.flag("--server"))
		if err != nil || n <= 0 {
			return errors.New(hetznerUsage)
		}
		if err := h.orders.CancelNow(ctx, n, h.flag("--confirm")); err != nil {
			return err
		}
		fmt.Printf("Server %d is cancelled.\n", n)
		return nil
	}
	hours, err := h.number("--after")
	if err != nil {
		return err
	}
	if (hours == 0) != hasFlag(h.args, "--keep") {
		return errors.New(hetznerUsage)
	}
	if _, err := h.orders.Refresh(ctx); err != nil {
		return err
	}
	if err := h.orders.Plan(ctx, h.flag("--order"), hours); err != nil {
		return err
	}
	if hours == 0 {
		fmt.Println("The planned cancellation is withdrawn. The server keeps running and costing money.")
		return nil
	}
	fmt.Printf("Planned: the server is cancelled in %g hours. ALL DATA on it is lost then.\n", hours)
	return nil
}

// cancelDue is run by the scheduler. "open: N" tells it whether to go on.
func (h *hetznerCLI) cancelDue(ctx context.Context) error {
	done, open, err := h.orders.CancelDue(ctx)
	for _, r := range done {
		fmt.Printf("cancelled: server %d (%s)\n", r.Server, r.IP)
	}
	fmt.Printf("open: %d\n", open)
	return err
}

func (h *hetznerCLI) wait(ctx context.Context) error {
	_, err := h.waitForDelivery(ctx, h.flag("--order"))
	return err
}

// emitServer writes a progress event for the Desktop app, which sets PROXKUBE_EVENTS=1.
func emitServer(ev hetzner.Event) {
	if os.Getenv("PROXKUBE_EVENTS") != "1" {
		return
	}
	if b, err := json.Marshal(ev); err == nil {
		fmt.Println(installpkg.EventPrefix + string(b))
	}
}

// stillWaiting shows a sign of life every five minutes, counted from the first
// server of a group.
func (h *hetznerCLI) stillWaiting(minutes int) {
	if h.waitSince.IsZero() {
		h.waitSince = time.Now()
	}
	if minutes > 0 && minutes%5 == 0 {
		fmt.Printf("  still waiting for the delivery (%d minutes)\n", int(time.Since(h.waitSince).Minutes()))
	}
}

// missed counts the failed questions in a row. A wrong login is the end at
// once, maintenance never: Robot comes back, and the order stays.
func missed(before int, err error) int {
	var ae *hetzner.APIError
	switch {
	case !errors.As(err, &ae):
	case ae.Maintenance():
		return 0
	case ae.Status == 401:
		return 1000
	}
	return before + 1
}

func (h *hetznerCLI) waitForDelivery(ctx context.Context, id string) (hetzner.Record, error) {
	if _, err := h.orders.Find(id); err != nil {
		return hetzner.Record{}, err
	}
	last, misses := "", 0
	emitServer(hetzner.Event{T: "server", ID: "delivery"})
	for minutes := 0; ; minutes++ {
		h.stillWaiting(minutes)
		_, err := h.orders.Refresh(ctx)
		if err != nil {
			if misses = missed(misses, err); misses > 10 {
				return hetzner.Record{}, err
			}
		} else {
			misses = 0
			r, err := h.orders.Find(id)
			if err != nil {
				return r, err
			}
			if r.Status != last {
				fmt.Printf("order %s: %s\n", id, r.Status)
				last = r.Status
			}
			switch {
			case r.Status == "cancelled":
				return r, fmt.Errorf("Hetzner cancelled order %s", id) //nolint:staticcheck // proper name
			case r.Status == "ready" && r.Server > 0:
				fmt.Printf("server %d (%s) is ready\n", r.Server, r.IP)
				return r, nil
			}
		}
		time.Sleep(time.Minute)
	}
}

var clusterName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

func (h *hetznerCLI) setup(ctx context.Context) error {
	if h.flag("--servers") != "" || h.flag("--orders") != "" {
		return h.setupGroup(ctx)
	}
	req := hetzner.Request{Confirm: h.flag("--confirm"), Reinstall: hasFlag(h.args, "--reinstall"), Cluster: h.clusterName()}
	if !clusterName.MatchString(req.Cluster) {
		return fmt.Errorf("cluster name %q: only lower-case letters, digits and -", req.Cluster)
	}
	order := h.flag("--order")
	if err := h.pickServer(ctx, order, &req); err != nil {
		return err
	}
	srv, err := h.client.Server(ctx, req.Server)
	if err != nil {
		return err
	}
	if err := h.checkConfigTarget(srv.IP); err != nil {
		return err
	}
	key, pub, err := h.sshKey(ctx)
	if err != nil {
		return err
	}
	remote := remoteFor(srv, key)
	p := &hetzner.Provisioner{Client: h.client, Remote: remote, PublicKey: pub, Log: func(s string) { fmt.Println(s) }, Emit: emitServer}
	host, err := p.Run(ctx, req)
	if errors.Is(err, hetzner.ErrNeedsConfirmation) && req.Confirm == "" && stdinIsTerminal() {
		fmt.Printf("\nALL DATA on server %d (%s, %s) will be ERASED.\n", srv.Number, srv.Name, srv.Product)
		req.Confirm = ask("Type its IP address to continue: ")
		host, err = p.Run(ctx, req)
	}
	if err != nil {
		return err
	}
	if order != "" {
		if err := h.orders.MarkProvisioned(order); err != nil {
			return err
		}
	}
	if err := remote.TrustLocally(ctx); err != nil {
		return err
	}
	if err := h.writeConfig(req, host, key); err != nil {
		return err
	}
	emitServer(hetzner.Event{T: "server", ID: "ready"})
	fmt.Printf("✓ Proxmox is ready on %s, config written to %s\n", host.IP, h.cfgPath)
	fmt.Println("  The server costs money until you cancel it in Robot – deleting the cluster does not do that.")
	return h.install()
}

// install goes on with the cluster if the user asked for it.
func (h *hetznerCLI) install() error {
	if !hasFlag(h.args, "--install") {
		fmt.Printf("Next: proxkube --config %s install\n", h.cfgPath)
		return nil
	}
	cfg, err := loadRuntimeConfig(h.cfgPath)
	if err != nil {
		return err
	}
	exportKubeconfig(cfg)
	return runInstallNative(cfg, h.cfgPath, installOptions{})
}

// pickServer resolves --order (waiting for its delivery) or --server.
func (h *hetznerCLI) pickServer(ctx context.Context, order string, req *hetzner.Request) error {
	if order != "" {
		rec, err := h.waitForDelivery(ctx, order)
		req.Server, req.Fresh = rec.Server, !rec.Provisioned
		return err
	}
	n, err := strconv.Atoi(h.flag("--server"))
	if err != nil || n <= 0 {
		return errors.New(hetznerUsage)
	}
	req.Server = n
	return nil
}

func (h *hetznerCLI) clusterName() string {
	if n := h.flag("--name"); n != "" {
		return n
	}
	if n := h.env["CLUSTER_NAME"]; n != "" {
		return n
	}
	return "hetzner"
}

// checkConfigTarget keeps the setup from rewriting the config of another cluster.
func (h *hetznerCLI) checkConfigTarget(ip string) error {
	const example = "192.168.1.10" // PROXMOX_HOST in proxkube.env.example
	if cur := h.env["PROXMOX_HOST"]; cur != "" && cur != ip && cur != example {
		return fmt.Errorf("%s belongs to the Proxmox host %s – use another file with --config", h.cfgPath, cur)
	}
	return nil
}

func (h *hetznerCLI) writeConfig(req hetzner.Request, host hetzner.Host, key string) error {
	if len(h.env) == 0 {
		if err := core.CreateConfigFromExample(h.cfgPath, false); err != nil {
			return err
		}
	}
	number := strconv.Itoa(req.Server)
	values := map[string]string{
		"CLUSTER_NAME": req.Cluster, "DEPLOY_TARGET": "hetzner",
		"PROXMOX_HOST": host.IP, "PROXMOX_USER": "root", "PROXMOX_SSH_KEY": key, "TEMPLATE_SSH_KEY_FILE": key + ".pub",
		"PROXMOX_NODE": host.Node, "PROXMOX_STORAGE": "local-lvm", "PROXMOX_BRIDGE": "vmbr1",
		"PROXMOX_API_TOKEN_ID": host.TokenID, "PROXMOX_API_TOKEN_SECRET": host.TokenSecret,
		"PROXMOX_API_INSECURE_TLS": "false", "PROXMOX_API_TLS_SHA256": host.TLSPin,
		"HETZNER_PUBLIC_IP": host.IP, "HETZNER_SERVER_NUMBER": number,
	}
	if h.env["HETZNER_SERVER_NUMBER"] != number { // first time: suggest sizes, later keep what the user changed
		s := hetzner.PlanSizes(host.RAMMiB, host.Cores, host.PoolGB)
		for k, v := range map[string]int{
			"CP_COUNT": 1, "CP_CORES": s.CPCores, "CP_MEMORY": s.CPMemory,
			"WORKER_COUNT": s.Workers, "WORKER_CORES": s.WorkerCores, "WORKER_MEMORY": s.WorkerMemory,
		} {
			values[k] = strconv.Itoa(v)
		}
		values["WORKER_DISK"] = fmt.Sprintf("%dG", s.WorkerDiskGB)
		fmt.Printf("  plan: control plane %d GB, %d worker(s) with %d GB RAM and %d GB disk each\n",
			s.CPMemory/1024, s.Workers, s.WorkerMemory/1024, s.WorkerDiskGB)
	}
	b, err := core.ReadConfigFile(h.cfgPath)
	if err != nil {
		return err
	}
	return core.WriteConfigFile(h.cfgPath, []byte(core.SetEnvValues(string(b), values)))
}

// sshKey returns the private key path and the public key, creating one if needed.
func (h *hetznerCLI) sshKey(ctx context.Context) (key, public string, err error) {
	ssh := filepath.Join(os.Getenv("HOME"), ".ssh")
	key = h.flag("--key")
	if key == "" {
		key = core.ExpandHome(h.setting("PROXMOX_SSH_KEY"))
	}
	if key == "" {
		key = filepath.Join(ssh, "id_ed25519")
		if _, err := os.Stat(key); err != nil {
			if _, err := os.Stat(filepath.Join(ssh, "id_rsa")); err == nil {
				key = filepath.Join(ssh, "id_rsa")
			}
		}
	}
	if _, err := os.Stat(key); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
			return "", "", err
		}
		if out, err := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "proxkube", "-f", key).CombinedOutput(); err != nil {
			return "", "", fmt.Errorf("create SSH key: %w: %s", err, strings.TrimSpace(string(out)))
		}
	}
	b, err := os.ReadFile(key + ".pub")
	if err != nil {
		return "", "", fmt.Errorf("public key missing (create it with: ssh-keygen -y -f %s > %s.pub): %w", key, key, err)
	}
	return key, strings.TrimSpace(string(b)), nil
}

func stdinIsTerminal() bool {
	st, err := os.Stdin.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func ask(prompt string) string {
	fmt.Print(prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(line)
}
