package main

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/hostsetup"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_setup.go – the first configuration: connect with Proxmox, look at it,
// suggest sizes, write the file.

func hostName(s string) string {
	if strings.Contains(s, "@") {
		return "Only the address, without the user"
	}
	return notFlag(s)
}

var openSetup = form("Your Proxmox server", "Step 1 of 2", "proxkube connects with an SSH key. If the server does not know it yet, it asks once for the password of root. proxkube does not see or store it.", "Connect",
	[]field{{label: "Address", note: "such as 192.168.1.10", need: true, check: hostName}}, func(v []string) tea.Cmd {
		return open("connect", connectPage(v[0]))
	})

// ── connect ───────────────────────────────────────────────────────────────────

type connectUIModel struct {
	screenBase
	cfg  runtimeConfig
	err  error
	busy bool
}

type keyDoneMsg struct{ err error }

type factsMsg struct {
	facts hostsetup.Facts
	err   error
}

func connectPage(host string) openFunc {
	return func(runtimeConfig, string) (screen, tea.Cmd) {
		cfg := runtimeConfig{ProxmoxHost: host, ProxmoxUser: "root", ProxmoxSSHKey: setupKey()}
		m := connectUIModel{cfg: cfg, busy: true}
		return newScreen(m), tea.ExecProcess(connectCommand(cfg), func(err error) tea.Msg { return keyDoneMsg{err} })
	}
}

// setupKey is the key proxkube uses: one that exists, or a new one.
func setupKey() string {
	dir := filepath.Join(os.Getenv("HOME"), ".ssh")
	for _, n := range []string{"id_ed25519", "id_rsa"} {
		if _, err := os.Stat(filepath.Join(dir, n+".pub")); err == nil {
			return filepath.Join(dir, n)
		}
	}
	return filepath.Join(dir, "id_ed25519")
}

// connectScript makes the key if there is none and hands it to the server. The
// password is asked for by ssh itself.
const connectScript = `key=$1 to=$2
set -e
mkdir -p "$(dirname "$key")"; chmod 700 "$(dirname "$key")"
[ -f "$key" ] || ssh-keygen -q -t ed25519 -N "" -C proxkube -f "$key"
if ssh -i "$key" -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10 "$to" true 2>/dev/null; then exit 0; fi
echo "Connecting with $to. Please enter its password once."
ssh -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10 "$to" 'umask 077; mkdir -p ~/.ssh; k=$(cat); grep -qxF "$k" ~/.ssh/authorized_keys 2>/dev/null || echo "$k" >> ~/.ssh/authorized_keys' < "$key.pub"
ssh -i "$key" -o BatchMode=yes -o ConnectTimeout=10 "$to" true`

func connectCommand(cfg runtimeConfig) *exec.Cmd {
	return exec.Command("sh", "-c", connectScript, "sh", cfg.ProxmoxSSHKey, cfg.ProxmoxUser+"@"+cfg.ProxmoxHost) //nolint:gosec // passed as arguments, checked in the form
}

func (m connectUIModel) update(msg tea.Msg) (connectUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case keyDoneMsg:
		if msg.err != nil {
			m.busy, m.err = false, fmt.Errorf("no connection with %s: wrong address or password, or root may not log in with one", m.cfg.ProxmoxHost)
			return m, nil
		}
		cfg := m.cfg
		return m, func() tea.Msg {
			out, err := sshpkg.Run(cfg, hostsetup.Script)
			if err != nil {
				return factsMsg{err: err}
			}
			f, err := hostsetup.Parse(out)
			return factsMsg{facts: f, err: err}
		}
	case factsMsg:
		m.busy, m.err = false, msg.err
		if msg.err == nil {
			m.backToMenu = true
			return m, open("sizes", sizesForm(m.cfg, msg.facts))
		}
	case tea.KeyPressMsg:
		if isBack(msg.String()) || msg.String() == "enter" {
			m.backToMenu = true
		}
	}
	return m, nil
}

func (m connectUIModel) page() ui.Page {
	p := ui.Page{Title: "Your Proxmox server", Sub: m.cfg.ProxmoxHost, Keys: []ui.Key{keyBack}}
	if m.err != nil {
		p.Body = ui.Result(false, "That did not work", m.err.Error(), m.width)
	} else {
		p.Body = ui.Loading(m.spinFrame, "Looking at the server …")
	}
	return p
}

// ── sizes ─────────────────────────────────────────────────────────────────────

func freeClusterName() string {
	for i := 1; ; i++ {
		n := "homelab"
		if i > 1 {
			n += strconv.Itoa(i)
		}
		if _, err := os.Stat(configPathFor(n)); err != nil && (i > 1 || !fileExists(core.DefaultConfigPath())) {
			return n
		}
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// configPathFor is where a new cluster is written: the first one to where
// proxkube looks by itself.
func configPathFor(name string) string {
	if def := core.DefaultConfigPath(); !fileExists(def) {
		return def
	}
	return filepath.Join(filepath.Dir(core.DefaultConfigPath()), name+".env")
}

func sizesForm(host runtimeConfig, f hostsetup.Facts) openFunc {
	plan := hostsetup.Recommend(f)
	intro := fmt.Sprintf("%s has %d cores and %.1f GB memory, %.1f GB of it free, and %s already. The values below fit in.", f.Node, f.Cores, float64(f.MemMiB)/1024, float64(f.AvailMiB)/1024, plural(len(f.Guests), "VM"))
	if plan.Tight {
		intro = fmt.Sprintf("%s has only %.1f GB memory free. Kubernetes needs at least 3 GB: please stop or shrink another VM first.", f.Node, float64(f.AvailMiB)/1024)
	}
	if !f.Bridge.IsValid() {
		intro += " It has no network bridge vmbr0, which the VMs need. For a rented server use Cluster → Set up rented servers."
	}
	var stores []string
	best := f.BestStorage()
	for _, s := range f.Storages {
		stores = append(stores, s.Name)
	}
	if stores == nil {
		stores = []string{"local-lvm"}
		best = stores[0]
	}
	mem := func(s string) string {
		if n, err := strconv.Atoi(s); err != nil || n < 2048 {
			return "At least 2048"
		}
		return ""
	}
	count := func(s string) string {
		if n, err := strconv.Atoi(s); err != nil || n < 0 || n > 20 {
			return "0 to 20"
		}
		return ""
	}
	ip := func(s string) string {
		if a, err := netip.ParseAddr(s); err != nil || !a.Is4() {
			return "That is not an address"
		}
		return ""
	}
	return form("Size of the cluster", "Step 2 of 2", intro, "Create the configuration",
		[]field{{label: "Name", value: freeClusterName(), need: true, check: nodeName},
			{label: "Control plane, memory in MB", value: strconv.Itoa(plan.CPMem), need: true, check: mem},
			{label: "Workers", note: "0: the apps run on the control plane", value: strconv.Itoa(plan.Workers), need: true, check: count},
			{label: "Worker, memory in MB", value: strconv.Itoa(max(plan.WorkerMem, 4096)), need: true, check: mem},
			{label: "Disks are stored on", value: best, options: stores},
			{label: "First address", note: "the workers get the next ones; nobody answered here", value: f.FreeIP(1 + plan.Workers), need: true, check: ip}},
		func(v []string) tea.Cmd {
			return openJob(jobSpec{title: "Create the configuration", reload: true, done: "Next: Cluster → Install", fn: func(say func(string)) error { return writeFirstConfig(host, f, plan, v, say) }, path: configPathFor(v[0])})
		})
}

func writeFirstConfig(host runtimeConfig, f hostsetup.Facts, plan hostsetup.Plan, v []string, say func(string)) error {
	path := configPathFor(v[0])
	if fileExists(path) {
		return fmt.Errorf("%s already exists, please choose another name", path)
	}
	say("→ Creating an API token on " + f.Node)
	id, secret, err := hostsetup.CreateToken(func(c string) (string, error) { return sshpkg.Run(host, c) }, v[0])
	if err != nil {
		return err
	}
	say("✓ " + id)
	workers, _ := strconv.Atoi(v[2])
	vmid := f.FreeVMID(200, 1)
	values := map[string]string{
		"CLUSTER_NAME": v[0], "KUBECONFIG_LOCAL": "$HOME/.kube/config-" + v[0],
		"PROXMOX_HOST": host.ProxmoxHost, "PROXMOX_USER": host.ProxmoxUser, "PROXMOX_SSH_KEY": host.ProxmoxSSHKey, "TEMPLATE_SSH_KEY_FILE": host.ProxmoxSSHKey + ".pub",
		"PROXMOX_NODE": f.Node, "PROXMOX_STORAGE": v[4], "PROXMOX_API_TOKEN_ID": id, "PROXMOX_API_TOKEN_SECRET": secret, "PROXMOX_API_INSECURE_TLS": "true", // Proxmox signs its certificate itself
		"CP_COUNT": "1", "CP_VMID_START": strconv.Itoa(vmid), "CP_CORES": strconv.Itoa(plan.CPCores), "CP_MEMORY": v[1], "CP_DISK": "50G", "CP_IP_START": v[5],
		"WORKER_COUNT": v[2], "WORKER_VMID_START": strconv.Itoa(f.FreeVMID(vmid+10, max(workers, 1))), "WORKER_CORES": strconv.Itoa(max(plan.WorkerCores, min(f.Cores, 4), 1)), "WORKER_MEMORY": v[3], "WORKER_DISK": "50G",
		"WORKER_IP_START":  core.IncrementIPv4(v[5], 1),
		"ADDON_LOCAL_PATH": "true", "ADDON_METRICS_SERVER": "true", "ADDON_HOMEPAGE": "true", "ADDON_TRAEFIK": "true",
	}
	if err := core.CreateConfigFromExample(path, false); err != nil {
		return err
	}
	if err := core.SetConfigValues(path, values); err != nil {
		_ = os.Remove(path) // ours, and not usable
		return err
	}
	say("✓ " + path)
	return nil
}
