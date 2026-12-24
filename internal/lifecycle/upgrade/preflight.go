package upgrade

// preflight.go — upgrade pre-flight checks.
// Scans cluster version, node readiness, kubelet version skew,
// and known deprecated API objects before a Kubernetes upgrade.

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/MarcelSchindel/proxkube/internal/core"
	doc "github.com/MarcelSchindel/proxkube/internal/observability/doctor"
)

// ── exported result type ──────────────────────────────────────────────────────

// PreflightData holds the full result of a pre-flight run.
type PreflightData struct {
	ClusterName    string
	CurrentVersion string
	CurrentMinor   int
	Sections       []doc.Section
	PassCount      int
	WarnCount      int
	FailCount      int
}

// ── API deprecation table ─────────────────────────────────────────────────────

// apiDeprecation describes one deprecated or removed API version.
// resource is the plural (used for dynamic client); kind is the display name.
type apiDeprecation struct {
	group       string
	version     string
	kind        string
	resource    string
	namespaced  bool
	deprecated  string // minor where deprecation was announced (e.g. "1.22")
	removed     string // minor where it stops being served (e.g. "1.25")
	replacement string
}

// knownDeprecations covers the main deprecations users still hit when upgrading
// modern kubeadm clusters. The list intentionally omits pre-1.16 removals.
var knownDeprecations = []apiDeprecation{
	{"extensions", "v1beta1", "Ingress", "ingresses", true, "1.14", "1.22", "networking.k8s.io/v1"},
	{"networking.k8s.io", "v1beta1", "Ingress", "ingresses", true, "1.19", "1.22", "networking.k8s.io/v1"},
	{"networking.k8s.io", "v1beta1", "IngressClass", "ingressclasses", false, "1.19", "1.22", "networking.k8s.io/v1"},
	{"rbac.authorization.k8s.io", "v1beta1", "Role", "roles", true, "1.17", "1.22", "rbac.authorization.k8s.io/v1"},
	{"rbac.authorization.k8s.io", "v1beta1", "RoleBinding", "rolebindings", true, "1.17", "1.22", "rbac.authorization.k8s.io/v1"},
	{"rbac.authorization.k8s.io", "v1beta1", "ClusterRole", "clusterroles", false, "1.17", "1.22", "rbac.authorization.k8s.io/v1"},
	{"rbac.authorization.k8s.io", "v1beta1", "ClusterRoleBinding", "clusterrolebindings", false, "1.17", "1.22", "rbac.authorization.k8s.io/v1"},
	{"apiextensions.k8s.io", "v1beta1", "CustomResourceDefinition", "customresourcedefinitions", false, "1.16", "1.22", "apiextensions.k8s.io/v1"},
	{"apiregistration.k8s.io", "v1beta1", "APIService", "apiservices", false, "1.19", "1.22", "apiregistration.k8s.io/v1"},
	{"admissionregistration.k8s.io", "v1beta1", "MutatingWebhookConfiguration", "mutatingwebhookconfigurations", false, "1.16", "1.22", "admissionregistration.k8s.io/v1"},
	{"admissionregistration.k8s.io", "v1beta1", "ValidatingWebhookConfiguration", "validatingwebhookconfigurations", false, "1.16", "1.22", "admissionregistration.k8s.io/v1"},
	{"certificates.k8s.io", "v1beta1", "CertificateSigningRequest", "certificatesigningrequests", false, "1.19", "1.22", "certificates.k8s.io/v1"},
	{"coordination.k8s.io", "v1beta1", "Lease", "leases", true, "1.19", "1.22", "coordination.k8s.io/v1"},
	{"storage.k8s.io", "v1beta1", "CSIDriver", "csidrivers", false, "1.19", "1.22", "storage.k8s.io/v1"},
	{"storage.k8s.io", "v1beta1", "CSINode", "csinodes", false, "1.17", "1.22", "storage.k8s.io/v1"},
	{"storage.k8s.io", "v1beta1", "StorageClass", "storageclasses", false, "1.19", "1.22", "storage.k8s.io/v1"},
	{"storage.k8s.io", "v1beta1", "VolumeAttachment", "volumeattachments", false, "1.19", "1.22", "storage.k8s.io/v1"},
	{"scheduling.k8s.io", "v1beta1", "PriorityClass", "priorityclasses", false, "1.14", "1.22", "scheduling.k8s.io/v1"},

	{"batch", "v1beta1", "CronJob", "cronjobs", true, "1.21", "1.25", "batch/v1"},
	{"discovery.k8s.io", "v1beta1", "EndpointSlice", "endpointslices", true, "1.21", "1.25", "discovery.k8s.io/v1"},
	{"events.k8s.io", "v1beta1", "Event", "events", true, "1.19", "1.25", "events.k8s.io/v1"},
	{"node.k8s.io", "v1beta1", "RuntimeClass", "runtimeclasses", false, "1.22", "1.25", "node.k8s.io/v1"},
	{"policy", "v1beta1", "PodDisruptionBudget", "poddisruptionbudgets", true, "1.21", "1.25", "policy/v1"},
	{"policy", "v1beta1", "PodSecurityPolicy", "podsecuritypolicies", false, "1.21", "1.25", "(removed; use Pod Security Admission)"},
	{"autoscaling", "v2beta1", "HorizontalPodAutoscaler", "horizontalpodautoscalers", true, "1.22", "1.25", "autoscaling/v2"},
	{"autoscaling", "v2beta2", "HorizontalPodAutoscaler", "horizontalpodautoscalers", true, "1.23", "1.26", "autoscaling/v2"},

	{"flowcontrol.apiserver.k8s.io", "v1beta1", "FlowSchema", "flowschemas", false, "1.23", "1.26", "flowcontrol.apiserver.k8s.io/v1"},
	{"flowcontrol.apiserver.k8s.io", "v1beta1", "PriorityLevelConfiguration", "prioritylevelconfigurations", false, "1.23", "1.26", "flowcontrol.apiserver.k8s.io/v1"},
	{"flowcontrol.apiserver.k8s.io", "v1beta2", "FlowSchema", "flowschemas", false, "1.26", "1.29", "flowcontrol.apiserver.k8s.io/v1"},
	{"flowcontrol.apiserver.k8s.io", "v1beta2", "PriorityLevelConfiguration", "prioritylevelconfigurations", false, "1.26", "1.29", "flowcontrol.apiserver.k8s.io/v1"},
	{"flowcontrol.apiserver.k8s.io", "v1beta3", "FlowSchema", "flowschemas", false, "1.29", "1.32", "flowcontrol.apiserver.k8s.io/v1"},
	{"flowcontrol.apiserver.k8s.io", "v1beta3", "PriorityLevelConfiguration", "prioritylevelconfigurations", false, "1.29", "1.32", "flowcontrol.apiserver.k8s.io/v1"},

	{"storage.k8s.io", "v1beta1", "CSIStorageCapacity", "csistoragecapacities", true, "1.24", "1.27", "storage.k8s.io/v1"},
}

// ── entry point ───────────────────────────────────────────────────────────────

// GatherPreflight gathers all pre-flight sections and returns a PreflightData.
func GatherPreflight(cfg core.Config) (PreflightData, error) {
	d := PreflightData{ClusterName: cfg.ClusterName}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cs, err := core.NewK8sClient(cfg)
	if err != nil {
		return d, fmt.Errorf("k8s client: %w", err)
	}

	verSec, curVer, curMinor := preflightCheckVersion(cs)
	d.CurrentVersion = curVer
	d.CurrentMinor = curMinor
	d.Sections = append(d.Sections, verSec)

	d.Sections = append(d.Sections, preflightCheckNodes(ctx, cs))
	d.Sections = append(d.Sections, preflightCheckVersionSkew(ctx, cs))

	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		d.Sections = append(d.Sections, doc.Section{
			Title:   "Deprecated APIs",
			Summary: "skipped",
			Items:   []doc.Item{{Label: "kubeconfig", Value: err.Error(), Status: doc.Fail, Bar: -1}},
		})
	} else {
		dc, dErr := dynamic.NewForConfig(restCfg)
		if dErr != nil {
			d.Sections = append(d.Sections, doc.Section{
				Title:   "Deprecated APIs",
				Summary: "skipped",
				Items:   []doc.Item{{Label: "dynamic client", Value: dErr.Error(), Status: doc.Fail, Bar: -1}},
			})
		} else {
			d.Sections = append(d.Sections, preflightScanDeprecated(ctx, dc, curMinor))
		}
	}

	for _, s := range d.Sections {
		for _, it := range s.Items {
			switch it.Status {
			case doc.OK:
				d.PassCount++
			case doc.Warn:
				d.WarnCount++
			case doc.Fail:
				d.FailCount++
			}
		}
	}
	return d, nil
}

// ── individual checks ─────────────────────────────────────────────────────────

func preflightCheckVersion(cs *kubernetes.Clientset) (doc.Section, string, int) {
	sec := doc.Section{Title: "Cluster Version"}
	v, err := cs.Discovery().ServerVersion()
	if err != nil {
		sec.Items = append(sec.Items, doc.Item{Label: "kube-apiserver", Value: err.Error(), Status: doc.Fail, Bar: -1})
		sec.Summary = "unreachable"
		return sec, "", 0
	}
	full := strings.TrimSpace(v.GitVersion)
	minor := ParseMinor(v.Minor)
	if minor == 0 {
		minor = ParseMinor(full)
	}
	sec.Items = append(sec.Items, doc.Item{Label: "server version", Value: full, Status: doc.OK, Bar: -1})
	sec.Items = append(sec.Items, doc.Item{Label: "detected minor", Value: fmt.Sprintf("1.%d", minor), Status: doc.OK, Bar: -1})

	if latest := FetchLatestK8sVersion(); latest != "" {
		latestMinor := ParseMinor(latest)
		st := doc.OK
		note := "up to date"
		switch {
		case latestMinor > minor+3:
			st = doc.Fail
			note = fmt.Sprintf("%d minor versions behind — skip-level upgrades are not supported", latestMinor-minor)
		case latestMinor > minor:
			st = doc.Warn
			note = fmt.Sprintf("%d minor behind (%s)", latestMinor-minor, latest)
		}
		sec.Items = append(sec.Items, doc.Item{Label: "latest stable", Value: latest + "  — " + note, Status: st, Bar: -1})
	}
	sec.Summary = doc.Summarize(sec.Items)
	return sec, full, minor
}

func preflightCheckNodes(ctx context.Context, cs *kubernetes.Clientset) doc.Section {
	sec := doc.Section{Title: "Node Readiness"}
	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	list, err := cs.CoreV1().Nodes().List(listCtx, metav1.ListOptions{})
	if err != nil {
		sec.Items = append(sec.Items, doc.Item{Label: "list nodes", Value: err.Error(), Status: doc.Fail, Bar: -1})
		sec.Summary = "failed"
		return sec
	}
	if len(list.Items) == 0 {
		sec.Items = append(sec.Items, doc.Item{Label: "nodes", Value: "none", Status: doc.Fail, Bar: -1})
		sec.Summary = "empty"
		return sec
	}
	for _, n := range list.Items {
		ready := false
		reason := "unknown"
		for _, c := range n.Status.Conditions {
			if c.Type == corev1.NodeReady {
				ready = c.Status == corev1.ConditionTrue
				if !ready {
					reason = c.Reason
					if strings.TrimSpace(c.Message) != "" {
						reason = c.Reason + " — " + c.Message
					}
				}
				break
			}
		}
		st := doc.OK
		val := "Ready"
		if !ready {
			st = doc.Fail
			val = "NotReady (" + reason + ")"
		}
		sec.Items = append(sec.Items, doc.Item{Label: n.Name, Value: val, Status: st, Bar: -1})
	}
	sec.Summary = doc.Summarize(sec.Items)
	return sec
}

func preflightCheckVersionSkew(ctx context.Context, cs *kubernetes.Clientset) doc.Section {
	sec := doc.Section{Title: "Kubelet Version Skew"}
	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	list, err := cs.CoreV1().Nodes().List(listCtx, metav1.ListOptions{})
	if err != nil {
		sec.Items = append(sec.Items, doc.Item{Label: "list nodes", Value: err.Error(), Status: doc.Fail, Bar: -1})
		sec.Summary = "failed"
		return sec
	}
	minorSet := map[int]int{}
	versions := map[string]int{}
	for _, n := range list.Items {
		v := n.Status.NodeInfo.KubeletVersion
		versions[v]++
		minorSet[ParseMinor(v)]++
	}
	for v, count := range versions {
		sec.Items = append(sec.Items, doc.Item{Label: v, Value: fmt.Sprintf("%d node(s)", count), Status: doc.OK, Bar: -1})
	}
	if len(minorSet) > 1 {
		var minors []int
		for m := range minorSet {
			minors = append(minors, m)
		}
		sort.Ints(minors)
		skew := minors[len(minors)-1] - minors[0]
		st := doc.Warn
		msg := fmt.Sprintf("mixed minors %v — skew %d", minors, skew)
		if skew > 1 {
			st = doc.Fail
			msg += " (> 1; kubelets must be within one minor of the API server)"
		}
		sec.Items = append(sec.Items, doc.Item{Label: "version spread", Value: msg, Status: st, Bar: -1})
	}
	sec.Summary = doc.Summarize(sec.Items)
	return sec
}

// deprecatedFinding holds results for a single scanned deprecated API rule.
type deprecatedFinding struct {
	rule  apiDeprecation
	count int
	names []string
}

// scanDeprecatedRule lists objects for one deprecation rule and returns found names plus any error.
// Returns nil names and nil error when the API is simply not served (404/NoMatch).
func scanDeprecatedRule(ctx context.Context, dc dynamic.Interface, rule apiDeprecation) ([]string, error) {
	gvr := schema.GroupVersionResource{Group: rule.group, Version: rule.version, Resource: rule.resource}
	listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	list, err := dc.Resource(gvr).List(listCtx, metav1.ListOptions{Limit: 200})
	if err != nil {
		if apierrors.IsNotFound(err) ||
			strings.Contains(err.Error(), "could not find the requested resource") ||
			strings.Contains(err.Error(), "no matches for kind") {
			return nil, nil
		}
		return nil, err
	}
	var items []string
	for _, u := range list.Items {
		if rule.namespaced {
			ns := u.GetNamespace()
			name := u.GetName()
			if ns != "" {
				items = append(items, ns+"/"+name)
			} else {
				items = append(items, name)
			}
		} else {
			items = append(items, u.GetName())
		}
	}
	return items, nil
}

// findingToItems converts a single deprecatedFinding into doc.Item rows for the report.
func findingToItems(f deprecatedFinding) []doc.Item {
	head := fmt.Sprintf("%s.%s %s", f.rule.group, f.rule.version, f.rule.kind)
	val := fmt.Sprintf("%d in use — removed in %s, use %s", f.count, f.rule.removed, f.rule.replacement)
	items := []doc.Item{{Label: head, Value: val, Status: doc.Fail, Bar: -1}}
	maxShow := 5
	if len(f.names) < maxShow {
		maxShow = len(f.names)
	}
	for i := 0; i < maxShow; i++ {
		items = append(items, doc.Item{Label: f.names[i], Status: doc.Fail, Bar: -1})
	}
	if len(f.names) > maxShow {
		items = append(items, doc.Item{
			Label:  fmt.Sprintf("… %d more", len(f.names)-maxShow),
			Status: doc.Fail, Bar: -1,
		})
	}
	return items
}

func preflightScanDeprecated(ctx context.Context, dc dynamic.Interface, curMinor int) doc.Section {
	sec := doc.Section{Title: "Deprecated APIs"}
	if curMinor == 0 {
		sec.Items = append(sec.Items, doc.Item{Label: "scan", Value: "skipped — cluster version unknown", Status: doc.Warn, Bar: -1})
		sec.Summary = "skipped"
		return sec
	}

	var findings []deprecatedFinding
	scanned := 0

	for _, rule := range knownDeprecations {
		removedMinor := ParseMinor(rule.removed)
		if removedMinor <= curMinor || removedMinor > curMinor+3 {
			continue
		}
		scanned++
		names, err := scanDeprecatedRule(ctx, dc, rule)
		if err != nil {
			sec.Items = append(sec.Items, doc.Item{
				Label:  rule.group + "/" + rule.version + " " + rule.kind,
				Value:  "scan failed: " + err.Error(),
				Status: doc.Warn, Bar: -1,
			})
			continue
		}
		if len(names) == 0 {
			continue
		}
		findings = append(findings, deprecatedFinding{rule: rule, count: len(names), names: names})
	}

	if len(findings) == 0 {
		lbl := "no deprecated objects in use"
		if scanned == 0 {
			lbl = "no scan rules apply to 1." + strconv.Itoa(curMinor)
		}
		sec.Items = append(sec.Items, doc.Item{Label: lbl, Status: doc.OK, Bar: -1})
		sec.Summary = "clean"
		return sec
	}

	// Group findings by removed minor so the most urgent show first.
	sort.Slice(findings, func(i, j int) bool {
		ri := ParseMinor(findings[i].rule.removed)
		rj := ParseMinor(findings[j].rule.removed)
		if ri != rj {
			return ri < rj
		}
		return findings[i].rule.kind < findings[j].rule.kind
	})
	for _, f := range findings {
		sec.Items = append(sec.Items, findingToItems(f)...)
	}
	sec.Summary = doc.Summarize(sec.Items)
	return sec
}

// ── helpers ──────────────────────────────────────────────────────────────────

// ParseMinor parses the minor version number from a Kubernetes version string.
// Handles formats like "v1.28.3", "28+", "28", "1.28".
func ParseMinor(v string) int {
	s := strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.Split(s, ".")
	if len(parts) >= 2 {
		s = parts[1]
	} else if len(parts) == 1 {
		s = parts[0]
	}
	s = strings.TrimRight(s, "+")
	for i, c := range s {
		if c < '0' || c > '9' {
			s = s[:i]
			break
		}
	}
	n, _ := strconv.Atoi(s)
	return n
}
