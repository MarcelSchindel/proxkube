package upgrade

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/core"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	certpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/cert"
	doc "github.com/MarcelSchindel/proxkube/internal/observability/doctor"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// ── plan ──────────────────────────────────────────────────────────────────────

// Plan is what the user sees before an upgrade.
type Plan struct {
	Current string // lowest version of all nodes
	Targets []string
	Nodes   []NodeInfo
	Checks  []doc.Section
	Fails   int // checks that forbid the upgrade
}

// GatherPlan reads the cluster and finds the versions it can go to: the newest
// patch release of its own minor version and of the next one.
func GatherPlan(cfg core.Config) (Plan, error) {
	nodes, err := gatherNodes(cfg)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Nodes: nodes, Current: lowest(nodes), Targets: targets(nodes, fetchVersion)}
	pre, err := GatherPreflight(cfg)
	if err != nil {
		return Plan{}, err
	}
	p.Checks, p.Fails = pre.Sections, pre.FailCount
	return p, nil
}

func targets(nodes []NodeInfo, newest func(channel string) string) []string {
	cur, err := parseVersion(lowest(nodes))
	if err != nil {
		return nil
	}
	var out []string
	for _, minor := range []int{cur.minor, cur.minor + 1} {
		if v := newest(fmt.Sprintf("stable-%d.%d", cur.major, minor)); v != "" && CheckTarget(nodes, v) == nil {
			out = append(out, v)
		}
	}
	return out
}

// ── versions ──────────────────────────────────────────────────────────────────

type version struct{ major, minor, patch int }

var versionRe = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

func parseVersion(s string) (version, error) {
	m := versionRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return version{}, fmt.Errorf("%q is not a Kubernetes version like v1.38.0", s)
	}
	var v version
	v.major, _ = strconv.Atoi(m[1])
	v.minor, _ = strconv.Atoi(m[2])
	v.patch, _ = strconv.Atoi(m[3])
	return v, nil
}

func (v version) less(o version) bool {
	if v.major != o.major {
		return v.major < o.major
	}
	if v.minor != o.minor {
		return v.minor < o.minor
	}
	return v.patch < o.patch
}

func lowest(nodes []NodeInfo) string {
	low := ""
	var lowV version
	for _, n := range nodes {
		if v, err := parseVersion(n.Version); err == nil && (low == "" || v.less(lowV)) {
			low, lowV = n.Version, v
		}
	}
	return low
}

// ErrUpToDate means that every node already runs the target version.
var ErrUpToDate = errors.New("the cluster already runs this version")

// CheckTarget refuses what kubeadm cannot do: going back, or skipping a minor version.
func CheckTarget(nodes []NodeInfo, target string) error {
	want, err := parseVersion(target)
	if err != nil {
		return err
	}
	pending := false
	for _, n := range nodes {
		have, err := parseVersion(n.Version)
		if err != nil {
			return fmt.Errorf("%s: %w", n.Name, err)
		}
		switch {
		case want.less(have):
			return fmt.Errorf("%s already runs %s – a downgrade to %s is not possible", n.Name, n.Version, target)
		case want.major != have.major || want.minor > have.minor+1:
			return fmt.Errorf("%s runs %s – only one minor version at a time, so not directly to %s", n.Name, n.Version, target)
		case have.less(want):
			pending = true
		}
	}
	if !pending {
		return ErrUpToDate
	}
	return nil
}

// ── pipeline ──────────────────────────────────────────────────────────────────

// Event is one machine-readable progress event for the Desktop app. State is
// one of kubeadm, drain, kubelet, done, failed, skipped.
type Event struct {
	T     string `json:"t"` // always "upgrade"
	Idx   int    `json:"idx"`
	Total int    `json:"total"`
	Name  string `json:"name"`
	Role  string `json:"role"`
	From  string `json:"from"`
	To    string `json:"to"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// actions are the calls to the outside, replaced in tests.
type actions struct {
	nodes   func() ([]NodeInfo, error)
	kubectl func(args ...string) error
	run     func(ip, script string, timeout time.Duration, onLine func(string)) error
	ready   func(name, version string) error
	copies  func() error // waits until all volumes have all their copies again
	pause   func(time.Duration)
}

type pipeline struct {
	actions
	onLine func(string)
	emit   func(Event)
	target string
}

// RunUpgradePipeline brings every node to targetVersion, one after the other:
// first a control plane with "kubeadm upgrade apply", then the other control
// planes and the workers. Nodes that already have the version are skipped, so
// an interrupted upgrade can simply be started again.
func RunUpgradePipeline(cfg core.Config, targetVersion string, onLine func(string)) error {
	return RunUpgrade(cfg, targetVersion, onLine, nil)
}

// RunUpgrade is RunUpgradePipeline with events (emit may be nil).
func RunUpgrade(cfg core.Config, targetVersion string, onLine func(string), emit func(Event)) error {
	if emit == nil {
		emit = func(Event) {}
	}
	p := &pipeline{onLine: onLine, emit: emit, target: strings.TrimSpace(targetVersion), actions: realActions(cfg)}
	return p.execute()
}

func realActions(cfg core.Config) actions {
	return actions{
		nodes: func() ([]NodeInfo, error) { return gatherNodes(cfg) },
		kubectl: func(args ...string) error {
			out, err := kctl.Run(cfg, args...)
			if err != nil {
				return fmt.Errorf("%w: %s", err, lastLine(out))
			}
			return nil
		},
		run: func(ip, script string, timeout time.Duration, onLine func(string)) error {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			return sshpkg.VMStream(ctx, cfg, ip, core.BashCommand(script)+" 2>&1", onLine)
		},
		ready:  func(name, version string) error { return waitNode(cfg, name, version, 5*time.Minute) },
		copies: func() error { return waitCopies(cfg, 30*time.Minute) },
		pause:  time.Sleep,
	}
}

func isControlPlane(n NodeInfo) bool { return n.Role == "control-plane" || n.Role == "master" }

func (p *pipeline) execute() error {
	nodes, err := p.nodes()
	if err != nil {
		return err
	}
	if err := CheckTarget(nodes, p.target); errors.Is(err, ErrUpToDate) {
		p.onLine("✓ All nodes already run " + p.target)
		return nil
	} else if err != nil {
		return err
	}
	var order []NodeInfo
	for _, cp := range []bool{true, false} {
		for _, n := range nodes {
			if isControlPlane(n) == cp {
				order = append(order, n)
			}
		}
	}
	// "apply" upgrades the cluster itself and is done by exactly one control plane.
	applied := false
	for _, n := range order {
		applied = applied || isControlPlane(n) && n.Version == p.target
	}
	p.onLine(fmt.Sprintf("Upgrading %s → %s, %d nodes one after the other", lowest(nodes), p.target, len(order)))
	for i, n := range order {
		ev := Event{T: "upgrade", Idx: i + 1, Total: len(order), Name: n.Name, Role: n.Role, From: n.Version, To: p.target}
		if n.Version == p.target {
			p.onLine(fmt.Sprintf("── %s already runs %s", n.Name, p.target))
			ev.State = "skipped"
			p.emit(ev)
			continue
		}
		p.onLine(fmt.Sprintf("── %s (%s) %s → %s", n.Name, n.Role, n.Version, p.target))
		apply := isControlPlane(n) && !applied
		if err := p.node(n, order, apply, func(state string) { ev.State = state; p.emit(ev) }); err != nil {
			ev.State, ev.Error = "failed", err.Error()
			p.emit(ev)
			return fmt.Errorf("upgrade %s: %w – the other nodes keep running; after fixing the cause start the upgrade again, it continues here", n.Name, err)
		}
		applied = applied || apply
		ev.State = "done"
		p.emit(ev)
	}
	p.onLine("✓ Cluster upgrade complete")
	return nil
}

// node follows the order of the Kubernetes documentation: kubeadm first, and
// only then is the node emptied for the new kubelet. If kubeadm fails, no
// workload has been touched.
func (p *pipeline) node(n NodeInfo, all []NodeInfo, apply bool, state func(string)) error {
	indent := func(l string) { p.onLine("  " + l) }
	state("kubeadm")
	ver := strings.TrimPrefix(p.target, "v")
	step := "sudo kubeadm upgrade node"
	if apply {
		step = "sudo kubeadm upgrade apply " + p.target + " --yes"
	}
	if err := p.run(n.IP, repoScript(p.target)+installScript("kubeadm", ver)+step, 30*time.Minute, indent); err != nil {
		return fmt.Errorf("kubeadm: %w", err)
	}

	if hasElsewhere(n, all) {
		state("drain")
		p.onLine("  → moving the workloads to other nodes")
		defer func() { // also after an error: the node must not stay closed
			if err := p.uncordon(n.Name); err != nil {
				p.onLine(fmt.Sprintf("  WARN: %s is still closed for new workloads (%v) – kubectl uncordon %s", n.Name, err, n.Name))
			}
		}()
		if err := p.kubectl("drain", n.Name, "--ignore-daemonsets", "--delete-emptydir-data", "--force", "--timeout=10m"); err != nil {
			return fmt.Errorf("drain: %w", err)
		}
	} else {
		p.onLine("  → no other node can take the workloads, they stay here")
	}

	state("kubelet")
	script := installScript("kubelet kubectl", ver) + "sudo systemctl daemon-reload && sudo systemctl restart kubelet"
	if isControlPlane(n) {
		script += "\n" + certpkg.ReadyScript // its etcd too, before the next one stops
	}
	if err := p.run(n.IP, script, 15*time.Minute, indent); err != nil {
		return fmt.Errorf("kubelet: %w", err)
	}
	if err := p.ready(n.Name, p.target); err != nil {
		return err
	}
	if err := p.copies(); err != nil { // the next node may hold the only other copy
		return err
	}
	p.onLine(fmt.Sprintf("  ✓ %s runs %s", n.Name, p.target))
	return nil
}

func (p *pipeline) uncordon(name string) error {
	var err error
	for range 6 { // the API may still be restarting
		if err = p.kubectl("uncordon", name); err == nil {
			return nil
		}
		p.pause(10 * time.Second)
	}
	return err
}

// hasElsewhere reports whether another node can run the workloads of n.
func hasElsewhere(n NodeInfo, all []NodeInfo) bool {
	workers := false
	for _, o := range all {
		workers = workers || !isControlPlane(o)
	}
	for _, o := range all {
		if o.Name != n.Name && (!workers || !isControlPlane(o)) {
			return true
		}
	}
	return false
}

// repoScript points apt at the packages of the target's minor version. Every
// minor version has a repository of its own.
func repoScript(target string) string {
	minor := target[:strings.LastIndex(target, ".")]
	return `set -eo pipefail
export DEBIAN_FRONTEND=noninteractive
sudo mkdir -p -m 755 /etc/apt/keyrings
curl -fsSL --retry 3 https://pkgs.k8s.io/core:/stable:/` + minor + `/deb/Release.key | sudo gpg --batch --yes --dearmor -o /etc/apt/keyrings/kubernetes-apt-keyring.gpg
echo "deb [signed-by=/etc/apt/keyrings/kubernetes-apt-keyring.gpg] https://pkgs.k8s.io/core:/stable:/` + minor + `/deb/ /" | sudo tee /etc/apt/sources.list.d/kubernetes.list >/dev/null
sudo apt-get update -qq -o DPkg::Lock::Timeout=300
`
}

// installScript installs one version of the packages and keeps them held, so
// that a normal "apt upgrade" never touches them.
func installScript(packages, ver string) string {
	names := strings.Fields(packages)
	pinned := make([]string, 0, len(names))
	for _, p := range names {
		pinned = append(pinned, `"`+p+"="+ver+`-*"`)
	}
	return "set -eo pipefail\nexport DEBIAN_FRONTEND=noninteractive\n" +
		"sudo apt-get install -y -qq --allow-change-held-packages -o DPkg::Lock::Timeout=300 " + strings.Join(pinned, " ") + "\n" +
		"sudo apt-mark hold " + packages + " >/dev/null\n"
}

func gatherNodes(cfg core.Config) ([]NodeInfo, error) {
	d, err := GatherData(cfg)
	return d.Nodes, err
}

func waitNode(cfg core.Config, name, version string, timeout time.Duration) error {
	cs, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	last := "no answer"
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(5 * time.Second) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		n, err := cs.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
		cancel()
		if err != nil {
			last = err.Error()
			continue
		}
		last = "kubelet " + n.Status.NodeInfo.KubeletVersion + ", not ready"
		for _, c := range n.Status.Conditions {
			if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue && n.Status.NodeInfo.KubeletVersion == version {
				return nil
			}
		}
	}
	return fmt.Errorf("%s is not ready with %s after %s (%s)", name, version, timeout, last)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}
