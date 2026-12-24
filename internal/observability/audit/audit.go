// Package audit implements the `proxkube audit` read-only health and
// consistency report for a proxkube-managed cluster.  It runs a suite of
// non-destructive checks and emits a human-readable or JSON report.
//
// Exit-code semantics (enforced by the caller):
//
//	0 — all checks passed (or only skipped)
//	1 — one or more warnings
//	2 — one or more failures
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// Status is the outcome of a single audit check.
type Status string

const (
	StatusPass Status = "PASS"
	StatusWarn Status = "WARN"
	StatusFail Status = "FAIL"
	StatusSkip Status = "SKIP"
)

// Check holds the result of one audit check.
type Check struct {
	Section string   `json:"section"`
	Name    string   `json:"name"`
	Status  Status   `json:"status"`
	Message string   `json:"message,omitempty"`
	Details []string `json:"details,omitempty"`
}

// Report is the full audit result.
type Report struct {
	Cluster   string    `json:"cluster"`
	Version   string    `json:"proxkube_version"`
	Timestamp time.Time `json:"timestamp"`
	Checks    []Check   `json:"checks"`
	Summary   struct {
		Pass int `json:"pass"`
		Warn int `json:"warn"`
		Fail int `json:"fail"`
		Skip int `json:"skip"`
	} `json:"summary"`
}

// Options controls audit output behaviour.
type Options struct {
	JSON   bool
	OutDir string
}

// AddonRow is an alias for addon.Row so callers need not import internal/addon.
type AddonRow = addon.Row

// Deps holds the injected dependencies that the audit runner needs from the
// calling layer (typically cmd/proxkube).  All fields are required.
type Deps struct {
	// NewK8sClient builds a Kubernetes clientset from cfg.
	NewK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)

	// FetchAddonStatus returns the current status rows for all known addons.
	FetchAddonStatus func(cfg core.Config) ([]AddonRow, error)

	// FetchLatestHelmVersions returns a map of addon-name → latest chart
	// version string for the supplied rows.
	FetchLatestHelmVersions func(rows []AddonRow) map[string]string

	// AddonInstallType returns "helm", "manifest", or "" for a row.
	AddonInstallType func(row AddonRow) string

	// IsNewerChartVersion reports whether latest is newer than installed.
	IsNewerChartVersion func(installed, latest string) bool

	// AnyAddonUsesTailnet reports whether any addon requests tailnet exposure.
	AnyAddonUsesTailnet func(cfg core.Config) bool

	// FetchTraefikInternalHostname returns the MagicDNS hostname of the
	// tailnet-facing Traefik gateway, or "" if not yet resolved.
	FetchTraefikInternalHostname func(cfg core.Config) string

	// ExposableAddons is the list of addon names that support exposure.
	ExposableAddons []string

	// AddonNamespace returns the primary namespace for an addon name.
	AddonNamespace func(name string) string

	// IngressClassForExposure maps an exposure mode string to an IngressClass name.
	IngressClassForExposure func(mode string) string

	// ResolveAddonExposure returns the exposure mode string for addon within cfg.
	ResolveAddonExposure func(cfg core.Config, addonName string) string

	// IsGitopsEnforced reports whether GITOPS_ENFORCE=true.
	IsGitopsEnforced func(cfg core.Config) bool

	// Version is the proxkube binary version string (e.g. "dev", "1.2.3").
	Version string
}

// Run executes the full audit suite, prints results, and returns an error only
// for infrastructure failures (not check failures — those are reflected in the
// Report).  The caller is responsible for mapping Report.Summary to an exit code.
func Run(cfg core.Config, opts Options, deps Deps) (Report, error) {
	report := Report{
		Cluster:   cfg.ClusterName,
		Version:   deps.Version,
		Timestamp: time.Now().UTC(),
	}

	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		return report, fmt.Errorf("kubernetes client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Run all checks.  Each appends one or more Checks.
	report.Checks = append(report.Checks, CheckNodes(ctx, client)...)
	addonRows, addonChecks := CheckAddons(cfg, deps)
	report.Checks = append(report.Checks, addonChecks...)
	report.Checks = append(report.Checks, CheckChartUpdates(addonRows, deps)...)
	report.Checks = append(report.Checks, CheckTraefikInternal(ctx, client, cfg, deps)...)
	report.Checks = append(report.Checks, CheckExposureConsistency(ctx, client, cfg, addonRows, deps)...)
	report.Checks = append(report.Checks, CheckCertificates(ctx, client, cfg)...)
	report.Checks = append(report.Checks, CheckArgoApps(ctx, cfg)...)
	report.Checks = append(report.Checks, CheckGitopsEnforcement(cfg, deps)...)

	for _, c := range report.Checks {
		switch c.Status {
		case StatusPass:
			report.Summary.Pass++
		case StatusWarn:
			report.Summary.Warn++
		case StatusFail:
			report.Summary.Fail++
		case StatusSkip:
			report.Summary.Skip++
		}
	}

	if opts.OutDir != "" {
		if err := WriteReport(report, opts.OutDir); err != nil {
			fmt.Fprintf(os.Stderr, "audit: warn: could not write report: %v\n", err)
		}
	}

	if opts.JSON {
		b, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(b))
	} else {
		PrintText(report)
	}

	return report, nil
}

// ─── individual checks ────────────────────────────────────────────────────────

// CheckNodes verifies that all cluster nodes are Ready.
func CheckNodes(ctx context.Context, client *kubernetes.Clientset) []Check {
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return []Check{{Section: "Cluster", Name: "nodes-reachable", Status: StatusFail, Message: err.Error()}}
	}
	if len(nodes.Items) == 0 {
		return []Check{{Section: "Cluster", Name: "nodes-reachable", Status: StatusFail, Message: "no nodes found"}}
	}

	ready, notReady := 0, 0
	var details []string
	for _, n := range nodes.Items {
		if k8shelpers.NodeReadyStatus(n) == "Ready" {
			ready++
		} else {
			notReady++
			details = append(details, n.Name+": "+k8shelpers.NodeReadyStatus(n))
		}
	}

	check := Check{
		Section: "Cluster",
		Name:    "nodes-ready",
		Message: fmt.Sprintf("%d/%d Ready", ready, len(nodes.Items)),
		Details: details,
	}
	if notReady > 0 {
		check.Status = StatusFail
	} else {
		check.Status = StatusPass
	}
	return []Check{check}
}

// CheckAddons fetches and validates the addon installation status.
func CheckAddons(cfg core.Config, deps Deps) ([]AddonRow, []Check) {
	rows, err := deps.FetchAddonStatus(cfg)
	if err != nil {
		return nil, []Check{{Section: "Addons", Name: "addon-status", Status: StatusFail, Message: err.Error()}}
	}
	installed := 0
	for _, r := range rows {
		if r.Status == "installed" {
			installed++
		}
	}
	return rows, []Check{{
		Section: "Addons",
		Name:    "addon-status",
		Status:  StatusPass,
		Message: fmt.Sprintf("%d of %d addons installed", installed, len(rows)),
	}}
}

// CheckChartUpdates compares installed chart versions against the latest available.
func CheckChartUpdates(rows []AddonRow, deps Deps) []Check {
	if len(rows) == 0 {
		return nil
	}
	versions := deps.FetchLatestHelmVersions(rows)
	outdated := map[string]string{}
	noInfo := []string{}
	for _, r := range rows {
		if r.Status != "installed" || r.InstalledVersion == "" {
			continue
		}
		latest, ok := versions[r.Name]
		if !ok || latest == "" {
			if deps.AddonInstallType(r) == "helm" {
				noInfo = append(noInfo, r.Name)
			}
			continue
		}
		if deps.IsNewerChartVersion(r.InstalledVersion, latest) {
			outdated[r.Name] = fmt.Sprintf("%s → %s", r.InstalledVersion, latest)
		}
	}

	out := []Check{}
	if len(outdated) == 0 {
		out = append(out, Check{
			Section: "Addons",
			Name:    "chart-updates",
			Status:  StatusPass,
			Message: "all installed Helm addons are on latest chart version",
		})
	} else {
		names := make([]string, 0, len(outdated))
		for n := range outdated {
			names = append(names, n)
		}
		sort.Strings(names)
		details := make([]string, 0, len(names))
		for _, n := range names {
			details = append(details, n+": "+outdated[n])
		}
		out = append(out, Check{
			Section: "Addons",
			Name:    "chart-updates",
			Status:  StatusWarn,
			Message: fmt.Sprintf("%d addon(s) have newer chart versions", len(outdated)),
			Details: details,
		})
	}
	if len(noInfo) > 0 {
		sort.Strings(noInfo)
		out = append(out, Check{
			Section: "Addons",
			Name:    "chart-updates-unknown",
			Status:  StatusWarn,
			Message: fmt.Sprintf("could not determine latest version for %d helm addon(s)", len(noInfo)),
			Details: noInfo,
		})
	}
	return out
}

// CheckTraefikInternal verifies that the tailnet IngressClass is present when needed.
func CheckTraefikInternal(ctx context.Context, client *kubernetes.Clientset, cfg core.Config, deps Deps) []Check {
	if !deps.AnyAddonUsesTailnet(cfg) {
		return []Check{{
			Section: "Exposure",
			Name:    "traefik-internal",
			Status:  StatusSkip,
			Message: "no addon configured for tailnet exposure",
		}}
	}
	_, err := client.NetworkingV1().IngressClasses().Get(ctx, "traefik-internal", metav1.GetOptions{})
	if err != nil {
		return []Check{{
			Section: "Exposure",
			Name:    "traefik-internal",
			Status:  StatusFail,
			Message: "IngressClass 'traefik-internal' missing — run 'proxkube addon expose <addon> tailnet' to provision",
			Details: []string{err.Error()},
		}}
	}
	hn := deps.FetchTraefikInternalHostname(cfg)
	if hn == "" {
		return []Check{{
			Section: "Exposure",
			Name:    "traefik-internal",
			Status:  StatusWarn,
			Message: "IngressClass present but tailnet hostname not yet resolved",
		}}
	}
	return []Check{{
		Section: "Exposure",
		Name:    "traefik-internal",
		Status:  StatusPass,
		Message: "tailnet gateway ready at " + hn,
	}}
}

// CheckExposureConsistency verifies that live Ingress classes match env-var exposure config.
func CheckExposureConsistency(ctx context.Context, client *kubernetes.Clientset, cfg core.Config, rows []AddonRow, deps Deps) []Check {
	installed := installedAddonSet(rows)
	checked, mismatched := collectExposureMismatches(ctx, client, cfg, installed, deps)
	return exposureConsistencyResult(checked, mismatched)
}

func installedAddonSet(rows []AddonRow) map[string]bool {
	installed := map[string]bool{}
	for _, r := range rows {
		if r.Status == "installed" {
			installed[r.Name] = true
		}
	}
	return installed
}

func collectExposureMismatches(ctx context.Context, client *kubernetes.Clientset, cfg core.Config, installed map[string]bool, deps Deps) (int, []string) {
	var checked int
	var mismatched []string
	for _, a := range deps.ExposableAddons {
		if !installed[a] {
			continue
		}
		ns := deps.AddonNamespace(a)
		if ns == "" {
			continue
		}
		ings, err := client.NetworkingV1().Ingresses(ns).List(ctx, metav1.ListOptions{})
		if err != nil || len(ings.Items) == 0 {
			continue
		}
		wantClass := deps.IngressClassForExposure(deps.ResolveAddonExposure(cfg, a))
		for _, ing := range ings.Items {
			if ing.Spec.IngressClassName == nil {
				continue
			}
			checked++
			got := *ing.Spec.IngressClassName
			if got != wantClass {
				mismatched = append(mismatched,
					fmt.Sprintf("%s/%s: ADDON_%s_EXPOSURE expects class=%s, ingress uses class=%s",
						ns, ing.Name, strings.ToUpper(strings.ReplaceAll(a, "-", "_")), wantClass, got))
			}
		}
	}
	return checked, mismatched
}

func exposureConsistencyResult(checked int, mismatched []string) []Check {
	if checked == 0 {
		return []Check{{
			Section: "Exposure",
			Name:    "exposure-consistency",
			Status:  StatusSkip,
			Message: "no proxkube-managed Ingresses found",
		}}
	}
	if len(mismatched) == 0 {
		return []Check{{
			Section: "Exposure",
			Name:    "exposure-consistency",
			Status:  StatusPass,
			Message: fmt.Sprintf("%d ingress(es) match their ADDON_<X>_EXPOSURE setting", checked),
		}}
	}
	return []Check{{
		Section: "Exposure",
		Name:    "exposure-consistency",
		Status:  StatusFail,
		Message: fmt.Sprintf("%d ingress(es) diverge from env-var exposure", len(mismatched)),
		Details: mismatched,
	}}
}

// CheckCertificates checks TLS certificate validity via kubeadm PKI and cert-manager CRDs.
func CheckCertificates(ctx context.Context, client *kubernetes.Clientset, cfg core.Config) []Check {
	out := []Check{}

	if days, _, ok := k8shelpers.APIServerCertExpiry(cfg); ok {
		c := Check{Section: "Certificates", Name: "apiserver-cert"}
		switch {
		case days < 7:
			c.Status = StatusFail
			c.Message = fmt.Sprintf("apiserver cert expires in %dd — rotate now", days)
		case days < 30:
			c.Status = StatusWarn
			c.Message = fmt.Sprintf("apiserver cert expires in %dd", days)
		default:
			c.Status = StatusPass
			c.Message = fmt.Sprintf("apiserver cert valid for %dd", days)
		}
		out = append(out, c)
	}

	if _, err := client.CoreV1().Namespaces().Get(ctx, "cert-manager", metav1.GetOptions{}); err != nil {
		return out
	}
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return out
	}
	dc, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		return out
	}
	gvr := schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}
	list, err := dc.Resource(gvr).Namespace("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return out
	}
	var notReady []string
	var expiringSoon []string
	totalReady := 0
	for _, it := range list.Items {
		name := it.GetNamespace() + "/" + it.GetName()
		ready := certificateReadyStatus(it)
		if !ready {
			notReady = append(notReady, name)
			continue
		}
		totalReady++
		if days, ok := certificateDaysUntilExpiry(it); ok && days < 14 {
			expiringSoon = append(expiringSoon, fmt.Sprintf("%s: %dd", name, days))
		}
	}
	if len(notReady) > 0 {
		sort.Strings(notReady)
		out = append(out, Check{
			Section: "Certificates",
			Name:    "cert-manager-ready",
			Status:  StatusFail,
			Message: fmt.Sprintf("%d cert-manager Certificate(s) not Ready", len(notReady)),
			Details: notReady,
		})
	} else if totalReady > 0 {
		out = append(out, Check{
			Section: "Certificates",
			Name:    "cert-manager-ready",
			Status:  StatusPass,
			Message: fmt.Sprintf("%d cert-manager Certificate(s) Ready", totalReady),
		})
	}
	if len(expiringSoon) > 0 {
		sort.Strings(expiringSoon)
		out = append(out, Check{
			Section: "Certificates",
			Name:    "cert-manager-expiry",
			Status:  StatusWarn,
			Message: fmt.Sprintf("%d certificate(s) expire within 14 days", len(expiringSoon)),
			Details: expiringSoon,
		})
	}
	return out
}

// CheckArgoApps checks the health and sync status of ArgoCD Applications.
func CheckArgoApps(ctx context.Context, cfg core.Config) []Check {
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return nil
	}
	dc, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		return nil
	}
	gvr := schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	list, err := dc.Resource(gvr).Namespace("argocd").List(ctx, metav1.ListOptions{})
	if err != nil || len(list.Items) == 0 {
		return []Check{{
			Section: "GitOps",
			Name:    "argocd-apps",
			Status:  StatusSkip,
			Message: "no ArgoCD Applications found",
		}}
	}
	var degraded, outOfSync []string
	healthy := 0
	for _, it := range list.Items {
		name := it.GetName()
		health, _, _ := unstructured.NestedString(it.Object, "status", "health", "status")
		sync, _, _ := unstructured.NestedString(it.Object, "status", "sync", "status")
		if health != "Healthy" && health != "" {
			degraded = append(degraded, fmt.Sprintf("%s: health=%s", name, health))
		}
		if sync != "Synced" && sync != "" {
			outOfSync = append(outOfSync, fmt.Sprintf("%s: sync=%s", name, sync))
		}
		if health == "Healthy" && sync == "Synced" {
			healthy++
		}
	}
	out := []Check{}
	if len(degraded) == 0 && len(outOfSync) == 0 {
		out = append(out, Check{
			Section: "GitOps",
			Name:    "argocd-apps",
			Status:  StatusPass,
			Message: fmt.Sprintf("%d/%d ArgoCD Applications Healthy+Synced", healthy, len(list.Items)),
		})
		return out
	}
	if len(degraded) > 0 {
		sort.Strings(degraded)
		out = append(out, Check{
			Section: "GitOps",
			Name:    "argocd-apps-health",
			Status:  StatusFail,
			Message: fmt.Sprintf("%d Application(s) not Healthy", len(degraded)),
			Details: degraded,
		})
	}
	if len(outOfSync) > 0 {
		sort.Strings(outOfSync)
		out = append(out, Check{
			Section: "GitOps",
			Name:    "argocd-apps-sync",
			Status:  StatusWarn,
			Message: fmt.Sprintf("%d Application(s) out of sync", len(outOfSync)),
			Details: outOfSync,
		})
	}
	return out
}

// CheckGitopsEnforcement checks whether GITOPS_ENFORCE is enabled.
func CheckGitopsEnforcement(cfg core.Config, deps Deps) []Check {
	if !deps.IsGitopsEnforced(cfg) {
		return []Check{{
			Section: "GitOps",
			Name:    "gitops-enforce",
			Status:  StatusSkip,
			Message: "GITOPS_ENFORCE not enabled",
		}}
	}
	return []Check{{
		Section: "GitOps",
		Name:    "gitops-enforce",
		Status:  StatusPass,
		Message: "GITOPS_ENFORCE=true — imperative mutations are blocked",
	}}
}

// ─── unstructured helpers ─────────────────────────────────────────────────────

func certificateReadyStatus(it unstructured.Unstructured) bool {
	conds, _, _ := unstructured.NestedSlice(it.Object, "status", "conditions")
	for _, c := range conds {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		t, _ := cm["type"].(string)
		s, _ := cm["status"].(string)
		if t == "Ready" {
			return s == "True"
		}
	}
	return false
}

func certificateDaysUntilExpiry(it unstructured.Unstructured) (int, bool) {
	notAfter, _, _ := unstructured.NestedString(it.Object, "status", "notAfter")
	if notAfter == "" {
		return 0, false
	}
	t, err := time.Parse(time.RFC3339, notAfter)
	if err != nil {
		return 0, false
	}
	return int(time.Until(t).Hours() / 24), true
}

// ─── text report ──────────────────────────────────────────────────────────────

// PrintText writes a human-readable audit report to stdout.
func PrintText(r Report) {
	fmt.Printf("Cluster Audit — %s\n", r.Cluster)
	fmt.Printf("Generated: %s  ·  proxkube %s\n", r.Timestamp.Format(time.RFC3339), r.Version)
	fmt.Println(strings.Repeat("─", 72))

	grouped := map[string][]Check{}
	order := []string{}
	for _, c := range r.Checks {
		if _, ok := grouped[c.Section]; !ok {
			order = append(order, c.Section)
		}
		grouped[c.Section] = append(grouped[c.Section], c)
	}

	for _, section := range order {
		fmt.Printf("\n%s\n", section)
		for _, c := range grouped[section] {
			fmt.Printf("  %s  %-24s %s\n", StatusGlyph(c.Status), c.Name, c.Message)
			for _, d := range c.Details {
				fmt.Printf("       %s\n", d)
			}
		}
	}

	fmt.Println()
	fmt.Println(strings.Repeat("─", 72))
	fmt.Printf("Summary: %d pass · %d warn · %d fail · %d skip\n",
		r.Summary.Pass, r.Summary.Warn, r.Summary.Fail, r.Summary.Skip)
	switch {
	case r.Summary.Fail > 0:
		fmt.Println("Result: FAIL — one or more critical checks failed")
	case r.Summary.Warn > 0:
		fmt.Println("Result: WARN — review warnings above")
	default:
		fmt.Println("Result: PASS — cluster is healthy")
	}
}

// StatusGlyph returns a single-character glyph for a Status value.
func StatusGlyph(s Status) string {
	switch s {
	case StatusPass:
		return "✓"
	case StatusWarn:
		return "⚠"
	case StatusFail:
		return "✗"
	default:
		return "·"
	}
}

// WriteReport persists the report as both .json and .md files under outDir.
func WriteReport(r Report, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	stamp := r.Timestamp.Format("20060102-150405")
	base := fmt.Sprintf("%s/audit-%s-%s", strings.TrimRight(outDir, "/"), r.Cluster, stamp)

	jb, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(base+".json", jb, 0o644); err != nil {
		return err
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "# Audit report — %s\n\n", r.Cluster)
	fmt.Fprintf(&sb, "- Generated: %s\n- proxkube: %s\n- Summary: %d pass · %d warn · %d fail · %d skip\n\n",
		r.Timestamp.Format(time.RFC3339), r.Version,
		r.Summary.Pass, r.Summary.Warn, r.Summary.Fail, r.Summary.Skip)
	section := ""
	for _, c := range r.Checks {
		if c.Section != section {
			section = c.Section
			fmt.Fprintf(&sb, "\n## %s\n\n", section)
		}
		fmt.Fprintf(&sb, "- **%s** `%s` — %s\n", c.Status, c.Name, c.Message)
		for _, d := range c.Details {
			fmt.Fprintf(&sb, "  - %s\n", d)
		}
	}
	return os.WriteFile(base+".md", []byte(sb.String()), 0o644)
}
