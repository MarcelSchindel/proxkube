package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	readypkg "github.com/MarcelSchindel/proxkube/internal/cluster/ready"
	"github.com/MarcelSchindel/proxkube/internal/ha"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// ha_lab.go – `proxkube ha test --all`: acts out every failure the cluster must
// survive (internal/ha/drill.go) on the running cluster.

const (
	haTestNS    = "proxkube-ha-test"
	haTestLabel = "app.kubernetes.io/name=proxkube-ha-test"
)

// haEvent is one line for the Desktop app. State: planned | start | app |
// recover | apps | ok | failed | skipped; the seconds belong to the result.
type haEvent struct {
	T        string   `json:"t"` // "hatest"
	Idx      int      `json:"idx"`
	Total    int      `json:"total"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Host     string   `json:"host,omitempty"`
	VMs      []string `json:"vms,omitempty"`
	State    string   `json:"state"`
	Outage   int      `json:"outage"`
	Moved    int      `json:"moved,omitempty"`
	Recovery int      `json:"recovery,omitempty"`
	Error    string   `json:"error,omitempty"`
}

func newHAEvent(i, total int, s ha.Scenario, state string, r *ha.Result) haEvent {
	e := haEvent{T: "hatest", Idx: i + 1, Total: total, ID: s.ID, Name: s.Name, Host: s.Host, State: state, Error: s.Skip}
	for _, m := range s.Stop {
		e.VMs = append(e.VMs, m.Name)
	}
	if r != nil {
		sec := func(d time.Duration) int { return int(d.Round(time.Second).Seconds()) }
		e.Outage, e.Moved, e.Recovery = sec(r.Outage), sec(r.Moved), sec(r.Recovery)
		if r.Err != nil {
			e.Error = r.Err.Error()
		}
	}
	return e
}

func emitHA(e haEvent) {
	if os.Getenv("PROXKUBE_EVENTS") != "1" {
		return
	}
	if b, err := json.Marshal(e); err == nil {
		fmt.Println(installpkg.EventPrefix + string(b))
	}
}

// scenarioTitle says in one line what fails.
func scenarioTitle(s ha.Scenario) string {
	switch s.ID {
	case "lb":
		return "load balancer with the cluster address (" + s.Name + ")"
	case "cp":
		return "one control plane (" + s.Name + ")"
	case "worker":
		return "one worker (" + s.Name + ")"
	default:
		return "all cluster VMs on " + s.Name
	}
}

func runHATestAll(cfg runtimeConfig, yes bool) error {
	rep, err := haStatusLive(cfg)
	if err != nil {
		return err
	}
	lab, err := newHALab(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	all := ha.Scenarios(rep, lab.AddressHolder(ctx))
	if len(all) == 0 {
		return errors.New("nothing in this cluster exists more than once, so any failure stops it – there is nothing to test")
	}
	fmt.Printf("Failure test: %d scenarios, about %d minutes\n", len(all), 6*len(all))
	for i, s := range all {
		fmt.Printf("  %d. %s\n", i+1, scenarioTitle(s))
		emitHA(newHAEvent(i, len(all), s, "planned", nil))
	}
	fmt.Println("VMs are switched off hard, like in a power cut, and started again afterwards. The servers themselves keep running.")
	if !yes {
		return errors.New("nothing was switched off – start the test with --yes")
	}

	d := ha.NewDrill(lab)
	d.Log = func(s string) { fmt.Println(s) }
	d.Step = func(i int, s ha.Scenario, state string, r *ha.Result) {
		if state == "start" {
			fmt.Printf("\n[%d/%d] Failure of %s\n", i+1, len(all), scenarioTitle(s))
		}
		if r != nil {
			fmt.Println(resultLine(*r))
		}
		emitHA(newHAEvent(i, len(all), s, state, r))
	}
	results, err := d.Run(ctx, all)
	if err != nil {
		return err
	}
	haSpreadDNS(cfg)
	return haSummary(results)
}

func resultLine(r ha.Result) string {
	switch {
	case r.Skip != "":
		return "  – skipped, " + r.Skip
	case r.Err != nil:
		return "  ✗ " + r.Err.Error()
	}
	s := "  ✓ survived, the API answered all the time"
	if r.Outage > 0 {
		s = fmt.Sprintf("  ✓ survived, the API was gone for %s", r.Outage.Round(time.Second))
	}
	if r.Moved > 0 {
		s += fmt.Sprintf(", the test app moved within %s", r.Moved.Round(time.Second))
	}
	return s
}

// dnsNode asks the cluster whether DNS depends on a single node, and on which.
func dnsNode(cfg runtimeConfig) string {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	return dnsOnOneNode(pods.Items)
}

// haSpreadDNS repairs what the failures leave behind: CoreDNS pods that all
// moved to the same node stay there when the others come back.
func haSpreadDNS(cfg runtimeConfig) {
	if dnsNode(cfg) == "" {
		return
	}
	if _, err := kubectlRun(cfg, "-n", "kube-system", "rollout", "restart", "deployment/coredns"); err == nil {
		fmt.Println("→ Spreading CoreDNS over the nodes again")
	}
}

// haSummary is an error unless every scenario was survived.
func haSummary(results []ha.Result) error {
	ok, bad := 0, []string{}
	for _, r := range results {
		if r.Err == nil && r.Skip == "" {
			ok++
		} else {
			bad = append(bad, r.Name)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("the cluster survived %d of %d failures, not survived or not tested: %s", ok, len(results), strings.Join(bad, ", "))
	}
	fmt.Printf("\n✓ The cluster survived all %d failures\n", ok)
	fmt.Println("If a server stays off, Kubernetes moves the apps after about five minutes. With data on Longhorn it can take ten.")
	return nil
}

// freshConn uses a new connection for every request. An open one would keep
// pointing at the load balancer that has just been switched off.
type freshConn struct{ next http.RoundTripper }

func (f freshConn) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Close = true
	return f.next.RoundTrip(req)
}

// haLab is the real cluster behind ha.Lab.
type haLab struct {
	cfg   runtimeConfig
	pc    proxmox.Client
	probe *kubernetes.Clientset // short timeout
	kube  *kubernetes.Clientset
	mu    sync.Mutex
	vmids map[string]int
}

func newHALab(cfg runtimeConfig) (*haLab, error) {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return nil, err
	}
	client := func(timeout time.Duration) (*kubernetes.Clientset, error) {
		rc, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
		if err != nil {
			return nil, fmt.Errorf("load kubeconfig: %w", err)
		}
		rc.Timeout = timeout
		rc.Wrap(func(rt http.RoundTripper) http.RoundTripper { return freshConn{rt} })
		return kubernetes.NewForConfig(rc)
	}
	l := &haLab{cfg: cfg, pc: pc, vmids: map[string]int{}}
	if l.probe, err = client(3 * time.Second); err != nil {
		return nil, err
	}
	l.kube, err = client(20 * time.Second)
	return l, err
}

func (l *haLab) vmid(ctx context.Context, m ha.Member) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if id, ok := l.vmids[m.Name]; ok {
		return id, nil
	}
	vms, err := l.pc.ListQemuVMs(ctx, m.Host)
	if err != nil {
		return 0, err
	}
	for _, v := range vms {
		if v.Name == m.Name {
			l.vmids[m.Name] = v.VMID
			return v.VMID, nil
		}
	}
	return 0, fmt.Errorf("VM %s not found on %s", m.Name, m.Host)
}

func (l *haLab) waitStatus(ctx context.Context, m ha.Member, id int, want string, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		st, err := l.pc.GetVMCurrentStatus(ctx, m.Host, id)
		if err == nil && st.Status == want {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s is not %s after %s", m.Name, want, limit)
		case <-time.After(time.Second):
		}
	}
}

func (l *haLab) Stop(ctx context.Context, m ha.Member) error {
	id, err := l.vmid(ctx, m)
	if err != nil {
		return err
	}
	if err := l.pc.StopVM(ctx, m.Host, id); err != nil {
		return err
	}
	return l.waitStatus(ctx, m, id, "stopped", time.Minute)
}

func (l *haLab) Start(ctx context.Context, m ha.Member) error {
	id, err := l.vmid(ctx, m)
	if err != nil {
		return err
	}
	if st, err := l.pc.GetVMCurrentStatus(ctx, m.Host, id); err != nil || st.Status != "running" {
		if err := l.pc.StartVM(ctx, m.Host, id); err != nil {
			return err
		}
	}
	if err := l.waitStatus(ctx, m, id, "running", time.Minute); err != nil {
		return err
	}
	ip := l.lbIPs()[m.Name]
	if ip == "" {
		return nil // nodes report to Kubernetes themselves
	}
	for {
		if _, err := vmSSHCtx(ctx, l.cfg, ip, "systemctl is-active --quiet haproxy && systemctl is-active --quiet keepalived"); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s runs, but does not forward again", m.Name)
		case <-time.After(3 * time.Second):
		}
	}
}

// lbIPs maps the names of the load balancers to their own addresses.
func (l *haLab) lbIPs() map[string]string {
	out := map[string]string{}
	for _, p := range installpkg.BuildVMPlan(l.cfg) {
		if installpkg.RoleFromName(p.Name) == ha.RoleLB {
			out[p.Name] = p.IP
		}
	}
	return out
}

func (l *haLab) AddressHolder(ctx context.Context) string {
	vip := strings.TrimSpace(l.cfg.LBVIP)
	if vip == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for name, ip := range l.lbIPs() {
		if out, err := vmSSHCtx(ctx, l.cfg, ip, "ip -4 -o addr show"); err == nil && strings.Contains(out, " "+vip+"/") {
			return name
		}
	}
	return ""
}

func (l *haLab) API(ctx context.Context) error {
	return l.probe.Discovery().RESTClient().Get().AbsPath("/readyz").Do(ctx).Error()
}

func (l *haLab) Nodes(ctx context.Context) (ready, total int, err error) {
	nodes, err := l.kube.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, 0, err
	}
	seen, err := readypkg.Leases(ctx, l.kube)
	if err != nil {
		return 0, 0, err
	}
	ready, total = freshNodes(nodes.Items, seen)
	return ready, total, nil
}

func (l *haLab) Unready(ctx context.Context) (apps, volumes []string, err error) {
	all, err := readypkg.Workloads(ctx, l.kube)
	if err != nil {
		return nil, nil, err
	}
	for _, a := range all {
		if !strings.HasPrefix(a, haTestNS+"/") {
			apps = append(apps, a)
		}
	}
	vols, err := readypkg.Volumes(func(args ...string) (string, error) {
		return kubectlRunTimeout(l.cfg, 20*time.Second, args...)
	})
	return apps, readypkg.Incomplete(vols), err
}

// freshNodes counts the nodes that are ready and have renewed their lease (every
// ten seconds) lately.
func freshNodes(nodes []corev1.Node, seen map[string]time.Time) (ready, total int) {
	for _, n := range nodes {
		total++
		for _, c := range n.Status.Conditions {
			if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue && !readypkg.Silent(n.Name, seen) {
				ready++
			}
		}
	}
	return ready, total
}

// testApp is a program that does nothing. It prefers the given worker but may
// run anywhere, and it gives up a dead node after ten seconds instead of the
// five minutes that are normal.
func testApp(name, worker string) *appsv1.Deployment {
	labels := map[string]string{"app.kubernetes.io/name": haTestNS, "app.kubernetes.io/instance": name}
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					AutomountServiceAccountToken: new(bool),
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: ptr(true), RunAsUser: ptr(int64(65535)), SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					Containers: []corev1.Container{{
						Name: "app", Image: "registry.k8s.io/pause:3.10.2",
						SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: new(bool), ReadOnlyRootFilesystem: ptr(true), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}},
					}},
					Tolerations: []corev1.Toleration{
						{Key: "node.kubernetes.io/not-ready", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute, TolerationSeconds: ptr(int64(10))},
						{Key: "node.kubernetes.io/unreachable", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute, TolerationSeconds: ptr(int64(10))},
					},
					Affinity: &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{PreferredDuringSchedulingIgnoredDuringExecution: []corev1.PreferredSchedulingTerm{{
						Weight:     100,
						Preference: corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: corev1.LabelHostname, Operator: corev1.NodeSelectorOpIn, Values: []string{worker}}}},
					}}}},
				},
			},
		},
	}
}

func ptr[T any](v T) *T { return &v }

func (l *haLab) PlaceApp(ctx context.Context, worker string) error {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: haTestNS}}
	if _, err := l.kube.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	apps := l.kube.AppsV1().Deployments(haTestNS)
	if err := apps.DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{LabelSelector: haTestLabel}); err != nil {
		return err
	}
	name := fmt.Sprintf("app-%d", time.Now().UnixMilli())
	if _, err := apps.Create(ctx, testApp(name, worker), metav1.CreateOptions{}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	for {
		n, err := l.appNode(ctx, "app.kubernetes.io/instance="+name)
		if err == nil && n == worker {
			return nil
		}
		if err == nil && n != "" {
			return fmt.Errorf("it runs on %s instead of %s, is %s full or cordoned?", n, worker, worker)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("it does not start on %s", worker)
		case <-time.After(2 * time.Second):
		}
	}
}

func (l *haLab) AppNode(ctx context.Context) (string, error) { return l.appNode(ctx, haTestLabel) }

// appNode is where the newest ready pod runs. The pod on a dead node keeps its
// status for a while, the newer one is the replacement.
func (l *haLab) appNode(ctx context.Context, selector string) (string, error) {
	pods, err := l.probe.CoreV1().Pods(haTestNS).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return "", err
	}
	node, newest := "", time.Time{}
	for _, p := range pods.Items {
		if p.DeletionTimestamp != nil || p.CreationTimestamp.Time.Before(newest) {
			continue
		}
		for _, c := range p.Status.Conditions {
			if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
				node, newest = p.Spec.NodeName, p.CreationTimestamp.Time
			}
		}
	}
	return node, nil
}

func (l *haLab) Clean(ctx context.Context) {
	if err := l.kube.CoreV1().Namespaces().Delete(ctx, haTestNS, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		fmt.Printf("  warn: could not remove the test app, delete the namespace %s yourself: %v\n", haTestNS, err)
	}
}
