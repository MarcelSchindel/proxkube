package hetzner

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Provisioner turns a server into a Proxmox host.
type Provisioner struct {
	Client    *Client
	Remote    Remote
	PublicKey string
	Log       func(string)
	// Emit receives the progress for a graphical view (may be nil).
	Emit func(Event)
	// Wait replaces the pauses in tests.
	Wait func(context.Context, time.Duration) error

	number int    // of the server, for the events
	node   string // its Proxmox name
}

// Request says which server to set up and what may be erased.
type Request struct {
	Server int
	// Confirm is the server's IP address, typed by the user: consent to erase it.
	Confirm string
	// Fresh marks a newly ordered server: no confirmation needed while it still runs the rescue system.
	Fresh bool
	// Reinstall erases a server even if proxkube has set it up before.
	Reinstall bool
	// Cluster names the Proxmox API token.
	Cluster string
	// Node is the Proxmox node name ("pve" if empty).
	Node string
}

// Host is the finished Proxmox host.
type Host struct {
	IP, Node              string
	TokenID, TokenSecret  string
	TLSPin                string
	RAMMiB, Cores, PoolGB int
}

// ErrNeedsConfirmation means the server would be erased without consent.
var ErrNeedsConfirmation = errors.New("ALL DATA on the server will be erased – confirm with its IP address")

func (p *Provisioner) logf(format string, a ...any) { p.Log(fmt.Sprintf(format, a...)) }

func (p *Provisioner) sleep(ctx context.Context, d time.Duration) error {
	if p.Wait != nil {
		return p.Wait(ctx, d)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

const steps = 7

// Event is one machine-readable progress event of the setup, for the view in
// the Desktop app. T is always "server".
//
//	delivery|check|rescue|hardware|debian|kernel|proxmox|token|ready  a step begins
//	reboot|up                                                         the server restarts / answers again
//	facts                                                             Threads, RAMGB, Disks
//	network|cluster                                                   several servers are being joined (no Server)
type Event struct {
	T        string   `json:"t"`
	ID       string   `json:"id"`
	Server   int      `json:"server,omitempty"`
	Node     string   `json:"node,omitempty"`
	IP       string   `json:"ip,omitempty"`
	Location string   `json:"location,omitempty"`
	Threads  int      `json:"threads,omitempty"`
	RAMGB    int      `json:"ramGB,omitempty"`
	Disks    []string `json:"disks,omitempty"`
}

func (p *Provisioner) emit(ev Event) {
	if p.Emit != nil {
		ev.T, ev.Server, ev.Node = "server", p.number, p.node
		p.Emit(ev)
	}
}

func (p *Provisioner) step(n int, id, title string) {
	p.logf("[%d/%d] %s", n, steps, title)
	p.emit(Event{ID: id})
}

// system is what currently runs on the server.
type system struct {
	Kind  string // "rescue", "ours", "other", "" = no connection
	Ready bool   // ours and completely set up
	PVE   bool   // Proxmox kernel is running
	Boot  string
	Node  string // host name
}

const probeScript = `if [ -f /etc/proxkube-hetzner ]; then echo kind=ours; grep -q '^ready' /etc/proxkube-hetzner && echo ready=1
elif [ -x /root/.oldroot/nfs/install/installimage ]; then echo kind=rescue; else echo kind=other; fi
uname -r | grep -q pve && echo pve=1; echo "node=$(hostname -s)"; echo "boot=$(cat /proc/sys/kernel/random/boot_id)"`

func (p *Provisioner) probe(ctx context.Context) (system, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := p.Remote.Run(ctx, "bash -s", probeScript)
	var s system
	for _, l := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch k {
		case "kind":
			s.Kind = v
		case "ready":
			s.Ready = true
		case "pve":
			s.PVE = true
		case "boot":
			s.Boot = v
		case "node":
			s.Node = v
		}
	}
	return s, err
}

// InstalledAs is the name of the Proxmox node that proxkube has made of the
// server, or "" when it is something else or does not answer.
func (p *Provisioner) InstalledAs(ctx context.Context) string {
	if now, err := p.probe(ctx); err == nil && now.Kind == "ours" {
		return now.Node
	}
	return ""
}

// Run brings the server from whatever it is to a finished Proxmox host. It can
// be repeated after an interruption and continues where it stopped.
func (p *Provisioner) Run(ctx context.Context, r Request) (Host, error) {
	srv, err := p.prepare(ctx, r)
	if err != nil {
		return Host{}, err
	}
	p.step(7, "token", "creating the Proxmox API token")
	return p.finish(ctx, srv, r.Cluster)
}

// prepare leaves the server with a running Proxmox VE.
func (p *Provisioner) prepare(ctx context.Context, r Request) (Server, error) {
	if r.Node == "" {
		r.Node = nodeName
	}
	p.number, p.node = r.Server, r.Node
	p.step(1, "check", "checking the server")
	srv, err := p.Client.Server(ctx, r.Server)
	if err != nil {
		return srv, err
	}
	if err := srv.usable(); err != nil {
		return srv, err
	}
	p.logf("  %s", strings.Join(strings.Fields(fmt.Sprintf("#%d %s (%s, %s) %s", srv.Number, srv.Name, srv.Product, srv.DC, srv.IP)), " "))
	p.emit(Event{ID: "up", Server: srv.Number, IP: srv.IP, Location: srv.DC})
	if srv.Cancelled {
		p.logf("  WARN: this server is cancelled and will be switched off (paid until %s)", srv.PaidUntil)
	}

	now, _ := p.probe(ctx)
	switch {
	case now.Kind != "ours" || r.Reinstall:
		if strings.TrimSpace(r.Confirm) != srv.IP {
			if now = p.delivered(ctx, r, now); now.Kind != "rescue" {
				return srv, fmt.Errorf("%w (%s)", ErrNeedsConfirmation, srv.IP)
			}
		}
		if now, err = p.reinstall(ctx, srv, now, r.Node); err != nil {
			return srv, err
		}
	case now.Node != "" && now.Node != r.Node:
		// the name of a Proxmox node cannot be changed any more
		return srv, fmt.Errorf("this server already runs as %q, but it is to become %q – it has to be erased for that (--reinstall)", now.Node, r.Node)
	default:
		p.logf("  proxkube has already installed this server – continuing without erasing anything")
	}
	if !now.Ready {
		if err := p.installProxmox(ctx, now); err != nil {
			return srv, err
		}
	}
	if _, err := p.runJob(ctx, "tune", script("tune", nil), 15*time.Minute); err != nil {
		return srv, err
	}
	return srv, nil
}

// delivered waits until a new server answers with the rescue system it is
// delivered with. Only that proves it is still empty: anything else may have
// been installed by the user in the meantime and needs a typed confirmation.
func (p *Provisioner) delivered(ctx context.Context, r Request, now system) system {
	if !r.Fresh {
		return system{}
	}
	if now.Kind != "" {
		return now
	}
	p.logf("  waiting for the new server to answer")
	s, err := p.waitFor(ctx, 15*time.Minute, "the new server", func(s system) bool { return s.Kind != "" })
	if err != nil {
		return system{}
	}
	return s
}

func (s Server) usable() error {
	switch {
	case s.IP == "":
		return fmt.Errorf("server %d has no IPv4 address – add one in Robot (IPs → order Primary IPv4)", s.Number)
	case s.Status != "" && s.Status != "ready":
		return fmt.Errorf("server %d is not ready yet (status: %s)", s.Number, s.Status)
	case !s.Rescue:
		return fmt.Errorf("server %d has no rescue system", s.Number)
	}
	return nil
}

// reinstall erases the server and leaves it running a fresh Debian.
func (p *Provisioner) reinstall(ctx context.Context, srv Server, now system, node string) (system, error) {
	p.step(2, "rescue", "starting the rescue system")
	if now.Kind == "rescue" {
		p.logf("  already running")
	} else if err := p.bootRescue(ctx, srv); err != nil {
		return system{}, err
	}

	p.step(3, "hardware", "checking the hardware")
	out, err := p.Remote.Run(ctx, "bash -s", factsScript)
	if err != nil {
		return system{}, fmt.Errorf("read hardware: %w", err)
	}
	facts, err := parseFacts(out)
	if err != nil {
		return system{}, err
	}
	if err := facts.check(); err != nil {
		return system{}, err
	}
	disks, rest, err := pickDisks(facts.Disks)
	if err != nil {
		return system{}, err
	}
	p.logf("  %d threads, %d GB RAM, system on %s", facts.Cores, (facts.RAMMiB+512)/1024, describeDisks(disks))
	seen := Event{ID: "facts", Threads: facts.Cores, RAMGB: (facts.RAMMiB + 512) / 1024}
	for _, d := range disks {
		seen.Disks = append(seen.Disks, fmt.Sprintf("%d GB", d.Size/1e9))
	}
	p.emit(seen)
	if len(rest) > 0 {
		p.logf("  not used and not erased: %s", describeDisks(rest))
	}

	p.step(4, "debian", "installing Debian 13 (about 5 minutes)")
	body := script("installimage", map[string]string{
		"CONFIG":       installConfig(facts, disks, node),
		"POST_INSTALL": script("post-install", map[string]string{"PUBLIC_KEY": strings.TrimSpace(p.PublicKey)}),
	})
	log, err := p.runJob(ctx, "installimage", body, time.Hour)
	if err != nil {
		return system{}, err
	}
	key := hostKeyLine.FindStringSubmatch(log)
	if key == nil || !strings.Contains(log, "PK_POST_OK") {
		return system{}, fmt.Errorf("Debian is installed, but its host key could not be read – see /root/.proxkube in the rescue system") //nolint:staticcheck // proper name
	}

	p.logf("  restarting into the new system")
	p.reboot(ctx)
	if err := p.Remote.Pin(key[1]); err != nil {
		return system{}, err
	}
	return p.waitFor(ctx, 15*time.Minute, "the new Debian", func(s system) bool { return s.Kind == "ours" })
}

var hostKeyLine = regexp.MustCompile(`(?m)^PK_HOSTKEY (ssh-ed25519 [A-Za-z0-9+/=]+)\s*$`)

func describeDisks(d []Disk) string {
	names := make([]string, len(d))
	for i, x := range d {
		names[i] = fmt.Sprintf("%s (%d GB)", x.Name, x.Size/1e9)
	}
	return strings.Join(names, ", ")
}

func (p *Provisioner) bootRescue(ctx context.Context, srv Server) error {
	fp, err := p.Client.EnsureKey(ctx, p.PublicKey)
	if err != nil {
		return err
	}
	hostKeys, err := p.Client.ActivateRescue(ctx, srv.Number, fp)
	if err != nil {
		return fmt.Errorf("activate rescue system: %w", err)
	}
	if err := p.Client.Reset(ctx, srv.Number); err != nil {
		return fmt.Errorf("reset server: %w", err)
	}
	p.logf("  server restarted, waiting for the rescue system (2–5 minutes)")
	p.emit(Event{ID: "reboot"})
	deadline, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	for {
		// The rescue system brings its own host key: pin whatever answers, keep it once it is the rescue system.
		if err := p.Remote.Forget(); err != nil {
			return err
		}
		if s, _ := p.probe(deadline); s.Kind == "rescue" {
			p.emit(Event{ID: "up"})
			break
		}
		if p.sleep(deadline, 10*time.Second) != nil {
			return fmt.Errorf("the rescue system did not come up within 15 minutes – check the server in Robot and run the setup again")
		}
	}
	if len(hostKeys) == 0 {
		return nil
	}
	seen, err := p.Remote.Fingerprints(ctx)
	if err != nil {
		return err
	}
	for _, s := range seen {
		for _, k := range hostKeys {
			if strings.EqualFold(s, k) {
				p.logf("  host key matches the one Robot reports")
				return nil
			}
		}
	}
	return fmt.Errorf("the host key of %s is not the one Robot reports – stopped, nothing was erased", srv.IP)
}

// reboot restarts the server; the connection breaks, so errors mean nothing.
func (p *Provisioner) reboot(ctx context.Context) {
	p.emit(Event{ID: "reboot"})
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, _ = p.Remote.Run(ctx, "nohup sh -c 'sleep 2; systemctl reboot || reboot' >/dev/null 2>&1 &", "")
}

func (p *Provisioner) waitFor(ctx context.Context, timeout time.Duration, what string, ok func(system) bool) (system, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	last := errors.New("still the previous system")
	for {
		s, err := p.probe(ctx)
		if err == nil && ok(s) {
			p.emit(Event{ID: "up"})
			return s, nil
		}
		if err != nil {
			last = err
		}
		if p.sleep(ctx, 10*time.Second) != nil {
			return system{}, fmt.Errorf("waiting for %s: no answer within %s – the setup can simply be started again (last answer: %w)", what, timeout, last)
		}
	}
}

func (p *Provisioner) installProxmox(ctx context.Context, now system) error {
	p.step(5, "kernel", "installing the Proxmox kernel (about 5 minutes)")
	if now.PVE {
		p.logf("  already running")
	} else {
		if _, err := p.runJob(ctx, "pve-kernel", script("pve-kernel", nil), time.Hour); err != nil {
			return err
		}
		p.logf("  restarting into the Proxmox kernel")
		p.reboot(ctx)
		if _, err := p.waitFor(ctx, 15*time.Minute, "the Proxmox kernel", func(s system) bool { return s.PVE && s.Boot != now.Boot }); err != nil {
			return err
		}
	}
	p.step(6, "proxmox", "installing Proxmox VE (about 5 minutes)")
	_, err := p.runJob(ctx, "pve", script("pve", nil), time.Hour)
	return err
}

var tokenSecret = regexp.MustCompile(`"value"\s*:\s*"([^"]+)"`)

const hostScript = `set -e
echo "node=$(hostname -s)"
awk '/MemTotal/{print "ram=" int($2/1024)}' /proc/meminfo
echo "cores=$(nproc)"
echo "pool=$(lvs --noheadings --units g --nosuffix -o lv_size vg0/data | cut -d. -f1 | tr -d ' ')"
echo "pin=$(openssl x509 -in /etc/pve/local/pve-ssl.pem -pubkey -noout | openssl pkey -pubin -outform der | sha256sum | cut -d' ' -f1)"
`

const tokenScript = `pveum user token remove root@pam %[1]s >/dev/null 2>&1 || true
pveum user token add root@pam %[1]s --privsep 0 --comment proxkube --output-format json
`

// finish reads what the cluster config needs. The answer contains the token
// secret, so it is never logged.
func (p *Provisioner) finish(ctx context.Context, srv Server, cluster string) (Host, error) {
	token := "proxkube-" + cluster
	out, err := p.Remote.Run(ctx, "bash -s", hostScript+fmt.Sprintf(tokenScript, token))
	if err != nil {
		return Host{}, fmt.Errorf("create API token: %w", err)
	}
	h, err := parseHost(srv, out)
	if err != nil {
		return Host{}, err
	}
	h.TokenID = "root@pam!" + token
	if m := tokenSecret.FindStringSubmatch(out); m != nil {
		h.TokenSecret = m[1]
	}
	if h.TokenSecret == "" {
		return Host{}, fmt.Errorf("proxmox did not return a complete API token")
	}
	return h, nil
}

// readHost is finish without a token.
func (p *Provisioner) readHost(ctx context.Context, srv Server) (Host, error) {
	out, err := p.Remote.Run(ctx, "bash -s", hostScript)
	if err != nil {
		return Host{}, fmt.Errorf("read the Proxmox host: %w", err)
	}
	return parseHost(srv, out)
}

func parseHost(srv Server, out string) (Host, error) {
	h := Host{IP: srv.IP}
	for _, l := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch k {
		case "node":
			h.Node = v
		case "ram":
			h.RAMMiB, _ = strconv.Atoi(v)
		case "cores":
			h.Cores, _ = strconv.Atoi(v)
		case "pool":
			h.PoolGB, _ = strconv.Atoi(v)
		case "pin":
			h.TLSPin = v
		}
	}
	if h.Node == "" || len(h.TLSPin) != 64 {
		return Host{}, fmt.Errorf("the Proxmox host did not report its name and certificate")
	}
	return h, nil
}
