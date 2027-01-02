package mobile

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// State is everything the app shows; the server refreshes it in the background.
type State struct {
	Cluster   string            `json:"cluster"`
	Version   string            `json:"version"`
	K8s       string            `json:"k8s"`
	Time      time.Time         `json:"time"`
	Actions   bool              `json:"actions"`
	Problems  []Problem         `json:"problems"`
	Nodes     []Node            `json:"nodes"`
	Apps      []App             `json:"apps"`
	Links     []Link            `json:"links"`
	Volumes   []Volume          `json:"volumes"`
	Events    []Event           `json:"events"`
	PVE       *PVE              `json:"pve"`
	Certs     []Cert            `json:"certs"`
	Backups   []Backup          `json:"backups"`
	AppBackup *AppBackup        `json:"appBackup"` // null: not set up
	Updates   []Update          `json:"updates"`
	Errors    map[string]string `json:"errors"` // source → why its data is missing
}

// Node is one Kubernetes node. CPU/Mem are -1 without metrics-server.
type Node struct {
	Name    string   `json:"name"`
	Role    string   `json:"role"`
	Ready   bool     `json:"ready"`
	Cordon  bool     `json:"cordon"`
	Version string   `json:"version"`
	IP      string   `json:"ip"`
	CPU     int64    `json:"cpu"` // milli
	MaxCPU  int64    `json:"maxCpu"`
	Mem     int64    `json:"mem"`
	MaxMem  int64    `json:"maxMem"`
	Pods    int      `json:"pods"`
	MaxPods int64    `json:"maxPods"`
	Warn    []string `json:"warn"` // e.g. DiskPressure
}

// App is one Deployment, StatefulSet or DaemonSet with its pods.
type App struct {
	NS     string `json:"ns"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Ready  int32  `json:"ready"`
	Want   int32  `json:"want"`
	Image  string `json:"image"`
	Reason string `json:"reason"`
	Pods   []Pod  `json:"pods"`
}

// Pod is one pod of an App.
type Pod struct {
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	Ready      bool      `json:"ready"`
	Restarts   int32     `json:"restarts"`
	Node       string    `json:"node"`
	Started    time.Time `json:"started"`
	Containers []string  `json:"containers"`
}

// Link is the address of a web interface (from an Ingress).
type Link struct {
	NS  string `json:"ns"`
	URL string `json:"url"`
}

// Volume is one PersistentVolumeClaim.
type Volume struct {
	NS    string `json:"ns"`
	Name  string `json:"name"`
	Phase string `json:"phase"`
	Size  int64  `json:"size"`
	Class string `json:"class"`
}

// Event is one recent warning.
type Event struct {
	Time   time.Time `json:"time"`
	NS     string    `json:"ns"`
	Object string    `json:"object"`
	Reason string    `json:"reason"`
	Text   string    `json:"text"`
}

// Cert is one TLS certificate.
type Cert struct {
	Name    string    `json:"name"`
	Expires time.Time `json:"expires"`
	Ready   bool      `json:"ready"`
}

// Backup is one Velero backup.
type Backup struct {
	Name  string    `json:"name"`
	Phase string    `json:"phase"`
	Time  time.Time `json:"time"`
}

// AppBackup is the nightly backup of the data of the apps.
type AppBackup struct {
	LastRun     *time.Time `json:"lastRun"`
	LastSuccess *time.Time `json:"lastSuccess"`
	Failed      bool       `json:"failed"`
}

// check finds out whether the last run had time enough and was not successful.
// A failure lasts until the next success, not only until the next run begins.
func (b *AppBackup) check(failedBefore bool, now time.Time) {
	done := b.LastRun == nil || b.LastSuccess != nil && !b.LastSuccess.Before(*b.LastRun)
	b.Failed = !done && (failedBefore || now.Sub(*b.LastRun) > backupTime)
}

// backupTime is what a backup may take, the first one copies everything.
const backupTime = 8 * time.Hour

type collector struct {
	k8s     kubernetes.Interface
	raw     rest.Interface // for API groups without a typed client
	apiHost string         // host:port of the API server, for its certificate
	pve     *pveClient
	updates *updateChecker
	base    State // constant fields

	backupFailed bool // what the last look has shown
}

const maxEvents = 15

// collect builds a new State. A failing source is noted in Errors; only when
// the Kubernetes API itself does not answer is an error returned.
func (c *collector) collect(ctx context.Context) (*State, error) {
	s := c.base
	s.Time, s.Errors = time.Now(), map[string]string{}
	list := metav1.ListOptions{ResourceVersion: "0"} // from the API server's cache

	nodes, err := c.k8s.CoreV1().Nodes().List(ctx, list)
	if err != nil {
		return nil, err
	}
	pods, err := c.k8s.CoreV1().Pods("").List(ctx, list)
	if err != nil {
		return nil, err
	}
	if s.Apps, s.Updates, err = c.apps(ctx, list, pods.Items); err != nil {
		return nil, err
	}
	s.Nodes = c.nodes(ctx, nodes.Items, pods.Items, s.Errors)
	if v, err := c.k8s.Discovery().ServerVersion(); err == nil {
		s.K8s = v.GitVersion
	}
	s.Links = c.links(ctx, list)
	s.Volumes = c.volumes(ctx, list, s.Errors)
	s.Events = c.events(ctx)
	s.Certs = c.certs(ctx, s.Errors)
	s.Backups = c.backups(ctx, s.Errors)
	s.AppBackup = c.appBackup(ctx, s.Errors)
	if c.pve != nil {
		if s.PVE, err = c.pve.collect(ctx); err != nil {
			s.Errors["pve"] = err.Error()
		}
	}
	s.Problems = findProblems(&s)
	return &s, nil
}

func (c *collector) nodes(ctx context.Context, nodes []corev1.Node, pods []corev1.Pod, errs map[string]string) []Node {
	var metrics struct {
		Items []struct {
			Metadata metav1.ObjectMeta            `json:"metadata"`
			Usage    map[string]resource.Quantity `json:"usage"`
		} `json:"items"`
	}
	if err := c.getRaw(ctx, "/apis/metrics.k8s.io/v1beta1/nodes", &metrics); err != nil {
		errs["metrics"] = "metrics-server"
	}
	podCount := map[string]int{}
	for i := range pods {
		if p := &pods[i]; p.Status.Phase == corev1.PodRunning || p.Status.Phase == corev1.PodPending {
			podCount[p.Spec.NodeName]++
		}
	}
	out := make([]Node, 0, len(nodes))
	for i := range nodes {
		v := nodeView(&nodes[i])
		v.Pods = podCount[v.Name]
		for _, m := range metrics.Items {
			if m.Metadata.Name == v.Name {
				cpu, mem := m.Usage["cpu"], m.Usage["memory"]
				v.CPU, v.Mem = cpu.MilliValue(), mem.Value()
			}
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b Node) int { return cmp.Or(cmp.Compare(a.Role, b.Role), cmp.Compare(a.Name, b.Name)) })
	return out
}

func nodeView(n *corev1.Node) Node {
	alloc := n.Status.Allocatable
	v := Node{
		Name: n.Name, Role: "worker", Cordon: n.Spec.Unschedulable, Version: n.Status.NodeInfo.KubeletVersion,
		CPU: -1, Mem: -1, MaxCPU: alloc.Cpu().MilliValue(), MaxMem: alloc.Memory().Value(),
		MaxPods: alloc.Pods().Value(), Warn: []string{},
	}
	if _, ok := n.Labels["node-role.kubernetes.io/control-plane"]; ok {
		v.Role = "control-plane"
	}
	for _, a := range n.Status.Addresses {
		if a.Type == corev1.NodeInternalIP && v.IP == "" {
			v.IP = a.Address
		}
	}
	for _, cond := range n.Status.Conditions {
		switch {
		case cond.Type == corev1.NodeReady:
			v.Ready = cond.Status == corev1.ConditionTrue
		case cond.Status == corev1.ConditionTrue:
			v.Warn = append(v.Warn, string(cond.Type))
		}
	}
	return v
}

func (c *collector) apps(ctx context.Context, list metav1.ListOptions, pods []corev1.Pod) ([]App, []Update, error) {
	byOwner := map[string][]Pod{}
	reasons := map[string]string{}
	for i := range pods {
		kind, name := podOwner(&pods[i])
		if name == "" {
			continue
		}
		key := kind + "/" + pods[i].Namespace + "/" + name
		p := podView(&pods[i])
		byOwner[key] = append(byOwner[key], p)
		if !p.Ready && p.Status != string(corev1.PodSucceeded) {
			reasons[key] = p.Status
		}
	}
	out := []App{}
	charts := map[string]string{} // namespace/chart → installed version
	add := func(kind string, m metav1.ObjectMeta, tpl corev1.PodTemplateSpec, ready, want int32) {
		key := kind + "/" + m.Namespace + "/" + m.Name
		a := App{NS: m.Namespace, Name: m.Name, Kind: kind, Ready: ready, Want: want, Pods: byOwner[key]}
		if a.Pods == nil {
			a.Pods = []Pod{}
		}
		if len(tpl.Spec.Containers) > 0 {
			a.Image = tpl.Spec.Containers[0].Image
		}
		if ready < want {
			a.Reason = reasons[key]
		}
		if ch := m.Labels["helm.sh/chart"]; ch != "" {
			charts[m.Namespace+"/"+ch] = ch
		}
		out = append(out, a)
	}
	deps, err := c.k8s.AppsV1().Deployments("").List(ctx, list)
	if err != nil {
		return nil, nil, err
	}
	for i := range deps.Items {
		d := &deps.Items[i]
		add("Deployment", d.ObjectMeta, d.Spec.Template, d.Status.ReadyReplicas, replicas(d.Spec.Replicas))
	}
	sts, err := c.k8s.AppsV1().StatefulSets("").List(ctx, list)
	if err != nil {
		return nil, nil, err
	}
	for i := range sts.Items {
		d := &sts.Items[i]
		add("StatefulSet", d.ObjectMeta, d.Spec.Template, d.Status.ReadyReplicas, replicas(d.Spec.Replicas))
	}
	ds, err := c.k8s.AppsV1().DaemonSets("").List(ctx, list)
	if err != nil {
		return nil, nil, err
	}
	for i := range ds.Items {
		d := &ds.Items[i]
		add("DaemonSet", d.ObjectMeta, d.Spec.Template, d.Status.NumberReady, d.Status.DesiredNumberScheduled)
	}
	slices.SortFunc(out, func(a, b App) int { return cmp.Or(cmp.Compare(a.NS, b.NS), cmp.Compare(a.Name, b.Name)) })
	return out, c.updates.compare(charts), nil
}

func replicas(r *int32) int32 {
	if r == nil {
		return 1
	}
	return *r
}

// podOwner returns the workload a pod belongs to; the ReplicaSet of a
// Deployment is named <deployment>-<pod-template-hash>.
func podOwner(p *corev1.Pod) (kind, name string) {
	for _, o := range p.OwnerReferences {
		if o.Controller == nil || !*o.Controller {
			continue
		}
		if hash := p.Labels["pod-template-hash"]; o.Kind == "ReplicaSet" && hash != "" {
			return "Deployment", strings.TrimSuffix(o.Name, "-"+hash)
		}
		return o.Kind, o.Name
	}
	return "", ""
}

func podView(p *corev1.Pod) Pod {
	v := Pod{Name: p.Name, Status: string(p.Status.Phase), Node: p.Spec.NodeName, Containers: []string{}}
	if p.Status.StartTime != nil {
		v.Started = p.Status.StartTime.Time
	}
	for _, c := range p.Spec.Containers {
		v.Containers = append(v.Containers, c.Name)
	}
	for _, cond := range p.Status.Conditions {
		if cond.Type == corev1.PodReady {
			v.Ready = cond.Status == corev1.ConditionTrue
		}
		if cond.Type == corev1.PodScheduled && cond.Status == corev1.ConditionFalse {
			v.Status = cond.Reason
		}
	}
	for _, cs := range slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses) {
		v.Restarts += cs.RestartCount
		if w := cs.State.Waiting; w != nil && w.Reason != "" && w.Reason != "PodInitializing" {
			v.Status = w.Reason
		}
	}
	if p.DeletionTimestamp != nil {
		v.Status = "Terminating"
	}
	return v
}

func (c *collector) links(ctx context.Context, list metav1.ListOptions) []Link {
	out := []Link{}
	ings, err := c.k8s.NetworkingV1().Ingresses("").List(ctx, list)
	if err != nil {
		return out
	}
	for i := range ings.Items {
		ing := &ings.Items[i]
		hosts := []string{}
		for _, r := range ing.Spec.Rules {
			hosts = append(hosts, r.Host)
		}
		// Tailscale ingresses get their full name in the status
		if cl := ing.Spec.IngressClassName; cl != nil && *cl == "tailscale" {
			hosts = hosts[:0]
			for _, lb := range ing.Status.LoadBalancer.Ingress {
				hosts = append(hosts, lb.Hostname)
			}
		}
		for _, h := range hosts {
			if l := (Link{NS: ing.Namespace, URL: "https://" + h}); h != "" && !strings.Contains(h, "*") && !slices.Contains(out, l) {
				out = append(out, l)
			}
		}
	}
	return out
}

func (c *collector) volumes(ctx context.Context, list metav1.ListOptions, errs map[string]string) []Volume {
	out := []Volume{}
	pvcs, err := c.k8s.CoreV1().PersistentVolumeClaims("").List(ctx, list)
	if err != nil {
		errs["volumes"] = err.Error()
		return out
	}
	for i := range pvcs.Items {
		p := &pvcs.Items[i]
		v := Volume{NS: p.Namespace, Name: p.Name, Phase: string(p.Status.Phase), Size: p.Spec.Resources.Requests.Storage().Value()}
		if p.Spec.StorageClassName != nil {
			v.Class = *p.Spec.StorageClassName
		}
		out = append(out, v)
	}
	return out
}

func (c *collector) events(ctx context.Context) []Event {
	out := []Event{}
	evs, err := c.k8s.CoreV1().Events("").List(ctx, metav1.ListOptions{FieldSelector: "type=Warning", Limit: 500})
	if err != nil {
		return out
	}
	for i := range evs.Items {
		e := &evs.Items[i]
		t := e.LastTimestamp.Time
		if t.IsZero() {
			t = e.EventTime.Time
		}
		if e.Series != nil {
			t = e.Series.LastObservedTime.Time
		}
		out = append(out, Event{Time: t, NS: e.Namespace, Object: e.InvolvedObject.Kind + "/" + e.InvolvedObject.Name, Reason: e.Reason, Text: truncate(e.Message, 300)})
	}
	slices.SortFunc(out, func(a, b Event) int { return b.Time.Compare(a.Time) })
	return out[:min(len(out), maxEvents)]
}

func (c *collector) certs(ctx context.Context, errs map[string]string) []Cert {
	out := []Cert{}
	if exp, err := servingCertExpiry(ctx, c.apiHost); err == nil {
		out = append(out, Cert{Name: "Kubernetes API", Expires: exp, Ready: true})
	}
	var list struct {
		Items []struct {
			Metadata metav1.ObjectMeta `json:"metadata"`
			Status   struct {
				NotAfter   *metav1.Time       `json:"notAfter"`
				Conditions []metav1.Condition `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := c.getRaw(ctx, "/apis/cert-manager.io/v1/certificates", &list); err != nil {
		if !k8serrors.IsNotFound(err) {
			errs["certs"] = err.Error()
		}
		return out
	}
	for _, it := range list.Items {
		v := Cert{Name: it.Metadata.Namespace + "/" + it.Metadata.Name}
		if it.Status.NotAfter != nil {
			v.Expires = it.Status.NotAfter.Time
		}
		for _, cond := range it.Status.Conditions {
			if cond.Type == "Ready" {
				v.Ready = cond.Status == metav1.ConditionTrue
			}
		}
		out = append(out, v)
	}
	return out
}

// servingCertExpiry reads the expiry of the API server certificate. kubeadm
// issues and renews all control-plane certificates together, so it stands for them.
func servingCertExpiry(ctx context.Context, host string) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Only the date is read, nothing is sent.
	conn, err := (&tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true}}).DialContext(ctx, "tcp", host) //nolint:gosec
	if err != nil {
		return time.Time{}, err
	}
	defer conn.Close()
	return conn.(*tls.Conn).ConnectionState().PeerCertificates[0].NotAfter, nil
}

func (c *collector) backups(ctx context.Context, errs map[string]string) []Backup {
	out := []Backup{}
	var list struct {
		Items []struct {
			Metadata metav1.ObjectMeta `json:"metadata"`
			Status   struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := c.getRaw(ctx, "/apis/velero.io/v1/backups", &list); err != nil {
		if !k8serrors.IsNotFound(err) {
			errs["backups"] = err.Error()
		}
		return out
	}
	for _, it := range list.Items {
		out = append(out, Backup{Name: it.Metadata.Name, Phase: it.Status.Phase, Time: it.Metadata.CreationTimestamp.Time})
	}
	slices.SortFunc(out, func(a, b Backup) int { return b.Time.Compare(a.Time) })
	return out[:min(len(out), 10)]
}

// appBackup looks at the CronJob of `proxkube app-backup`.
func (c *collector) appBackup(ctx context.Context, errs map[string]string) *AppBackup {
	cj, err := c.k8s.BatchV1().CronJobs("proxkube-backup").Get(ctx, "app-backup", metav1.GetOptions{})
	if err != nil {
		if !k8serrors.IsNotFound(err) {
			errs["appbackup"] = err.Error()
		}
		return nil
	}
	if cj.Spec.Suspend != nil && *cj.Spec.Suspend {
		return nil
	}
	out := &AppBackup{}
	if t := cj.Status.LastScheduleTime; t != nil {
		out.LastRun = &t.Time
	}
	if t := cj.Status.LastSuccessfulTime; t != nil {
		out.LastSuccess = &t.Time
	}
	out.check(c.backupFailed, time.Now())
	c.backupFailed = out.Failed
	return out
}

func (c *collector) getRaw(ctx context.Context, path string, out any) error {
	b, err := c.raw.Get().AbsPath(path).DoRaw(ctx)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
