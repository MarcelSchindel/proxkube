package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// ── data ──────────────────────────────────────────────────────────────────────

type securityData struct {
	clusterName string
	sections    []hSection
	summary     string // top-line badge: "Baseline met" / "<n> gap(s)"
	allOK       bool
}

// ── model ─────────────────────────────────────────────────────────────────────

type securitySubState int

const (
	securityLoading securitySubState = iota
	securityViewing
)

type securityUIModel struct {
	cfg        runtimeConfig
	sub        securitySubState
	width      int
	height     int
	spinFrame  int
	data       securityData
	scroll     int
	err        error
	backToMenu bool
}

func newSecurityUIModel(cfg runtimeConfig) securityUIModel {
	return securityUIModel{cfg: cfg, sub: securityLoading}
}

type securityDataMsg struct {
	data securityData
	err  error
}

func (m securityUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherSecurityData(cfg)
		return securityDataMsg{data: data, err: err}
	}
}

// ── checks ────────────────────────────────────────────────────────────────────

// systemNamespaces are created by kubeadm / CNI and never get PSA labels
// applied by proxkube — skip them when auditing.
var systemNamespaceSkip = map[string]bool{
	"kube-system":      true,
	"kube-public":      true,
	"kube-node-lease":  true,
	"default":          true,
	"flannel-system":   true,
	"kube-flannel":     true,
	"calico-system":    true,
	"calico-apiserver": true,
	"tigera-operator":  true,
}

// privilegedExpected lists namespaces where privileged PSA is the correct tier.
var privilegedExpected = map[string]bool{
	"cilium":          true,
	"kube-system":     true,
	"longhorn-system": true,
	"falco":           true,
	"tailscale":       true,
	"monitoring":      true,
	"loki":            true,
	"metallb-system":  true,
	"hubble-ui":       true,
}

func gatherSecurityData(cfg runtimeConfig) (securityData, error) {
	d := securityData{clusterName: cfg.ClusterName, allOK: true}

	client, err := newKubernetesClient(cfg)
	if err != nil {
		return d, fmt.Errorf("kubernetes client: %w", err)
	}
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return d, fmt.Errorf("kubeconfig: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	gaps := 0

	sec, g := secControlPlaneSection(ctx, cfg, restCfg.Host)
	d.sections = append(d.sections, sec)
	gaps += g

	sec, g = secPSASection(ctx, client)
	d.sections = append(d.sections, sec)
	gaps += g

	sec, g = secNetworkSection(ctx, cfg, client)
	d.sections = append(d.sections, sec)
	gaps += g

	d.sections = append(d.sections, secTLSSection(ctx, client, clusterDomain(cfg)))

	sec, g = secRuntimeSection(ctx, cfg, client)
	d.sections = append(d.sections, sec)
	gaps += g

	d.sections = append(d.sections, secGitOpsSection(ctx, client))

	sec, g = secBackupSection(ctx, cfg, client)
	d.sections = append(d.sections, sec)
	gaps += g

	sec, g = gatherOIDCStatusSection(cfg, ctx, client)
	d.sections = append(d.sections, sec)
	gaps += g

	if gaps == 0 {
		d.summary = "Baseline met"
	} else {
		d.summary = fmt.Sprintf("%d gap(s)", gaps)
		d.allOK = false
	}

	return d, nil
}

func secControlPlaneSection(ctx context.Context, cfg runtimeConfig, apiHost string) (hSection, int) {
	sec := hSection{title: "Control-Plane Hardening"}
	gaps := 0
	if apiServerHealthy(ctx, apiHost) {
		sec.items = append(sec.items, hItem{label: "API server reachable (mTLS)", status: hOK, bar: -1})
	} else {
		sec.items = append(sec.items, hItem{label: "API server unreachable", status: hFail, bar: -1})
		gaps++
	}
	if days, _, ok := k8sAPIServerCertExpiry(cfg); ok {
		switch {
		case days < 7:
			sec.items = append(sec.items, hItem{label: "apiserver cert", value: fmt.Sprintf("%dd — CRITICAL", days), status: hFail, bar: -1})
			gaps++
		case days < 30:
			sec.items = append(sec.items, hItem{label: "apiserver cert", value: fmt.Sprintf("%dd — expiring soon", days), status: hWarn, bar: -1})
		default:
			sec.items = append(sec.items, hItem{label: "apiserver cert", value: fmt.Sprintf("%dd remaining", days), status: hOK, bar: -1})
		}
	} else {
		sec.items = append(sec.items, hItem{label: "apiserver cert expiry unknown", status: hWarn, bar: -1})
	}
	sec.items = append(sec.items, hItem{label: "RBAC and NodeRestriction (kubeadm defaults)", status: hInfo, bar: -1})
	return sec, gaps
}

func secPSASection(ctx context.Context, client *kubernetes.Clientset) (hSection, int) {
	sec := hSection{title: "Pod Security Admission"}
	gaps := 0
	nsList, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		sec.items = append(sec.items, hItem{label: "Could not list namespaces", status: hFail, bar: -1})
		return sec, 1
	}
	var missing []string
	var privUnexpected []string
	labelled := 0
	audited := 0
	total := 0
	for _, ns := range nsList.Items {
		if systemNamespaceSkip[ns.Name] {
			continue
		}
		total++
		enforce, hasEnforce := ns.Labels["pod-security.kubernetes.io/enforce"]
		if !hasEnforce {
			missing = append(missing, ns.Name)
			continue
		}
		labelled++
		if _, ok := ns.Labels["pod-security.kubernetes.io/audit"]; ok {
			audited++
		}
		if enforce == "privileged" && !privilegedExpected[ns.Name] {
			privUnexpected = append(privUnexpected, ns.Name)
		}
	}
	sort.Strings(missing)
	sort.Strings(privUnexpected)

	switch {
	case total == 0:
		sec.items = append(sec.items, hItem{label: "No application namespaces to audit", status: hInfo, bar: -1})
	case len(missing) == 0:
		sec.items = append(sec.items, hItem{
			label:  "PSA enforce label",
			value:  fmt.Sprintf("%d/%d namespaces", labelled, total),
			status: hOK, bar: -1,
		})
	default:
		sec.items = append(sec.items, hItem{
			label:  "PSA enforce label",
			value:  fmt.Sprintf("%d/%d — %d missing", labelled, total, len(missing)),
			status: hFail, bar: -1,
		})
		gaps++
		for _, n := range missing {
			sec.items = append(sec.items, hItem{label: "missing: " + n, status: hFail, sub: true, bar: -1})
		}
	}
	if audited > 0 {
		sec.items = append(sec.items, hItem{
			label:  "restricted audit/warn",
			value:  fmt.Sprintf("%d/%d namespaces", audited, labelled),
			status: hOK, bar: -1,
		})
	}
	if len(privUnexpected) > 0 {
		sec.items = append(sec.items, hItem{
			label:  "unexpected privileged tier",
			value:  fmt.Sprintf("%d namespace(s)", len(privUnexpected)),
			status: hWarn, bar: -1,
		})
		for _, n := range privUnexpected {
			sec.items = append(sec.items, hItem{label: n, status: hWarn, sub: true, bar: -1})
		}
	}
	sec.summary = fmt.Sprintf("%d/%d labelled", labelled, total)
	return sec, gaps
}

func secNetworkSection(ctx context.Context, cfg runtimeConfig, client *kubernetes.Clientset) (hSection, int) {
	sec := hSection{title: "Network"}
	gaps := 0
	cni := detectCNI(ctx, client)
	enforced := cni != "" && enforcesNetworkPolicies(ctx, client, cni)
	switch {
	case enforced:
		sec.items = append(sec.items, hItem{
			label: "CNI with NetworkPolicy support", value: cni, status: hOK, bar: -1,
		})
	case cni != "":
		gaps++
		sec.items = append(sec.items, hItem{
			label: "Network policies have no effect", value: cni + " does not enforce them. Every pod reaches every other one. For new clusters choose Cilium or Calico (CNI_PLUGIN)", status: hWarn, bar: -1,
		})
	default:
		sec.items = append(sec.items, hItem{
			label: "CNI not detected (cilium/calico/flannel)", status: hWarn, bar: -1,
		})
		gaps++
	}
	npCount := countNetworkPolicies(ctx, client)
	switch {
	case npCount > 0 && !enforced:
		sec.items = append(sec.items, hItem{label: "NetworkPolicies defined, but not enforced", value: fmt.Sprintf("%d policy(ies)", npCount), status: hInfo, bar: -1})
	case npCount > 0:
		sec.items = append(sec.items, hItem{
			label:  "NetworkPolicies in use",
			value:  fmt.Sprintf("%d policy(ies)", npCount),
			status: hOK, bar: -1,
		})
	default:
		sec.items = append(sec.items, hItem{
			label:  "No NetworkPolicies defined (cluster is default-allow)",
			status: hWarn, bar: -1,
		})
	}
	switch {
	case !enforced:
		// said above, a second line about the setting would look like protection
	case envBool(cfg, "NETWORK_POLICIES_ENABLED", true):
		sec.items = append(sec.items, hItem{
			label:  "Default-deny-ingress baseline enabled",
			value:  "NETWORK_POLICIES_ENABLED=true",
			status: hOK, bar: -1,
		})
		if envBool(cfg, "NETWORK_POLICIES_STRICT_EGRESS", false) {
			sec.items = append(sec.items, hItem{
				label:  "Strict egress mode active (advanced)",
				status: hInfo, bar: -1,
			})
		}
	default:
		sec.items = append(sec.items, hItem{
			label:  "Default-deny baseline disabled (NETWORK_POLICIES_ENABLED=false)",
			status: hWarn, bar: -1,
		})
	}
	sec.summary = cni
	return sec, gaps
}

func secTLSSection(ctx context.Context, client *kubernetes.Clientset, domain string) hSection {
	sec := hSection{title: "TLS & Secret Management"}
	if namespaceExists(ctx, client, "cert-manager") {
		sec.items = append(sec.items, hItem{label: "cert-manager installed (auto TLS)", status: hOK, bar: -1})
	} else {
		status := hInfo // without a domain there is nothing to get a certificate for
		if domain != "" {
			status = hWarn
		}
		sec.items = append(sec.items, hItem{label: "cert-manager not installed", status: status, bar: -1})
	}
	if namespaceExists(ctx, client, "sealed-secrets") {
		sec.items = append(sec.items, hItem{label: "sealed-secrets installed (Git-stored secrets)", status: hOK, bar: -1})
	}
	if namespaceExists(ctx, client, "external-secrets") || namespaceExists(ctx, client, "vault") {
		sec.items = append(sec.items, hItem{label: "external-secrets / Vault available", status: hOK, bar: -1})
	}
	return sec
}

func secRuntimeSection(ctx context.Context, cfg runtimeConfig, client *kubernetes.Clientset) (hSection, int) {
	sec := hSection{title: "Runtime Security"}
	gaps := 0
	if kyvernoInstalledNative(ctx, client) {
		sec, gaps = secKyvernoItems(ctx, cfg, client, sec, gaps)
	} else {
		sec.items = append(sec.items, hItem{label: "Kyverno not installed (policy enforcement off)", status: hInfo, bar: -1})
	}
	secFalcoItems(ctx, cfg, client, &sec)
	return sec, gaps
}

func secKyvernoItems(ctx context.Context, cfg runtimeConfig, client *kubernetes.Clientset, sec hSection, gaps int) (hSection, int) {
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err == nil {
		if p, f, w, rc, kyErr := kyvernoSummary(ctx, restCfg); kyErr == nil {
			switch {
			case rc == 0:
				sec.items = append(sec.items, hItem{
					label: "Kyverno installed — scan pending", status: hInfo, bar: -1,
				})
			case f > 0:
				sec.items = append(sec.items, hItem{
					label:  "Kyverno violations",
					value:  fmt.Sprintf("%d fail · %d pass · %d warn · %d reports", f, p, w, rc),
					status: hFail, bar: -1,
				})
				gaps++
			case w > 0:
				sec.items = append(sec.items, hItem{
					label:  "Kyverno warnings",
					value:  fmt.Sprintf("%d warn · %d pass · %d reports", w, p, rc),
					status: hWarn, bar: -1,
				})
			default:
				sec.items = append(sec.items, hItem{
					label:  "Kyverno clean",
					value:  fmt.Sprintf("%d pass · %d reports", p, rc),
					status: hOK, bar: -1,
				})
			}
		}
	}
	if envBool(cfg, "KYVERNO_RESTRICT_PRIVILEGED_NS", true) {
		sec.items = append(sec.items, hItem{
			label:  "Restrict privileged namespaces policy active (Audit)",
			status: hOK, bar: -1,
		})
	}
	return sec, gaps
}

func secFalcoItems(ctx context.Context, cfg runtimeConfig, client *kubernetes.Clientset, sec *hSection) {
	if !namespaceExists(ctx, client, "falco") {
		sec.items = append(sec.items, hItem{label: "Falco not installed (no runtime detection)", status: hInfo, bar: -1})
		return
	}
	sec.items = append(sec.items, hItem{label: "Falco installed (runtime detection on)", status: hOK, bar: -1})
	mode := falcoResponseMode(cfg)
	switch mode {
	case "annotate":
		if cronjobExists(ctx, client, "falco", "falco-responder") {
			sec.items = append(sec.items, hItem{
				label: "Falco responder — annotate offending pods", status: hOK, bar: -1,
			})
		} else {
			sec.items = append(sec.items, hItem{
				label:  "FALCO_RESPONSE_MODE=annotate but CronJob missing",
				status: hWarn, bar: -1,
			})
		}
	case "kill":
		if cronjobExists(ctx, client, "falco", "falco-responder") {
			sec.items = append(sec.items, hItem{
				label:  "Falco responder — delete offending pods (aggressive)",
				status: hWarn, bar: -1,
			})
		} else {
			sec.items = append(sec.items, hItem{
				label:  "FALCO_RESPONSE_MODE=kill but CronJob missing",
				status: hWarn, bar: -1,
			})
		}
	default:
		sec.items = append(sec.items, hItem{
			label:  "Falco response engine off — detection only",
			status: hInfo, bar: -1,
		})
	}
}

func secGitOpsSection(ctx context.Context, client *kubernetes.Clientset) hSection {
	sec := hSection{title: "GitOps & Secret Protection"}
	if namespaceExists(ctx, client, "argocd") {
		sec.items = append(sec.items, hItem{label: "ArgoCD installed", status: hOK, bar: -1})
		sec.items = append(sec.items, hItem{
			label:  "Secret.data protected via ignoreDifferences",
			status: hInfo, bar: -1,
		})
		sec.items = append(sec.items, hItem{
			label:  "PSA labels delivered via managedNamespaceMetadata",
			status: hInfo, bar: -1,
		})
	} else {
		sec.items = append(sec.items, hItem{label: "ArgoCD not installed (imperative mode)", status: hInfo, bar: -1})
	}
	return sec
}

func secBackupSection(ctx context.Context, cfg runtimeConfig, client *kubernetes.Clientset) (hSection, int) {
	sec := hSection{title: "Backup Posture"}
	gaps := 0
	if item, ok := volumeBackupItem(ctx, cfg, client); ok {
		sec.items = append(sec.items, item)
	}
	snaps, err := gatherEtcdSnapshots(cfg)
	if err != nil || len(snaps.Snapshots) == 0 {
		sec.items = append(sec.items, hItem{
			label:  "No etcd snapshots found — run 'proxkube etcd-snap create'",
			status: hWarn, bar: -1,
		})
		return sec, gaps
	}
	newest := snaps.Snapshots[0].ModTime
	for _, s := range snaps.Snapshots {
		if s.ModTime.After(newest) {
			newest = s.ModTime
		}
	}
	age := time.Since(newest)
	days := int(age.Hours() / 24)
	label := fmt.Sprintf("etcd snapshots — %d on disk", len(snaps.Snapshots))
	switch {
	case days > 30:
		sec.items = append(sec.items, hItem{
			label: label, value: fmt.Sprintf("newest %dd old — stale", days), status: hFail, bar: -1,
		})
		gaps++
	case days > 7:
		sec.items = append(sec.items, hItem{
			label: label, value: fmt.Sprintf("newest %dd old", days), status: hWarn, bar: -1,
		})
	default:
		sec.items = append(sec.items, hItem{
			label: label, value: newestAge(age), status: hOK, bar: -1,
		})
	}
	return sec, gaps
}

// volumeBackupItem says whether the data of the apps is backed up. An etcd
// snapshot does not contain it, so a green line for etcd alone would mislead.
func volumeBackupItem(ctx context.Context, cfg runtimeConfig, client kubernetes.Interface) (hItem, bool) {
	pvcs, err := client.CoreV1().PersistentVolumeClaims("").List(ctx, metav1.ListOptions{})
	if err != nil || len(pvcs.Items) == 0 {
		return hItem{}, false
	}
	if out, err := kubectlRunTimeout(cfg, 10*time.Second, "get", "backups.velero.io", "-n", "velero", "-o", "json"); err == nil {
		if name, err := latestCompletedBackup(out); err == nil {
			return hItem{label: "Data of the apps is backed up", value: "Velero, " + name, status: hOK, bar: -1}, true
		}
		return hItem{label: "Data of the apps is not backed up", value: "Velero is installed, but has no completed backup", status: hWarn, bar: -1}, true
	}
	if out, err := kubectlRunTimeout(cfg, 10*time.Second, "get", "backuptargets.longhorn.io", "-n", "longhorn-system", "-o", "jsonpath={.items[*].spec.backupTargetURL}"); err == nil && strings.TrimSpace(out) != "" {
		return hItem{label: "Longhorn has a backup target", value: "whether each volume has a recurring backup is not checked", status: hInfo, bar: -1}, true
	}
	return hItem{label: "Data of the apps is not backed up", value: fmt.Sprintf("%d volumes. The cluster backups contain only Kubernetes itself. Velero saves the data too", len(pvcs.Items)), status: hWarn, bar: -1}, true
}

// ── OIDC status ───────────────────────────────────────────────────────────────

// gatherOIDCStatusSection checks kube-apiserver OIDC flags (SSH), the OIDC
// discovery endpoint (HTTP), and Authentik pod health (k8s API).
func gatherOIDCStatusSection(cfg runtimeConfig, ctx context.Context, client *kubernetes.Clientset) (hSection, int) {
	sec := hSection{title: "OIDC Integration"}
	gaps := 0

	g := oidcAPIServerItems(cfg, ctx, client, &sec)
	gaps += g

	oidcAuthentikPodItems(ctx, client, &sec)

	return sec, gaps
}

// oidcParseSSHOutput extracts issuerURL and clientID from the SSH grep output.
func oidcParseSSHOutput(out string) (issuerURL, clientID string) {
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if v := strings.TrimPrefix(line, "--oidc-issuer-url="); v != line {
			issuerURL = v
		} else if v := strings.TrimPrefix(line, "--oidc-client-id="); v != line {
			clientID = v
		}
	}
	return
}

// oidcAPIServerItems appends kube-apiserver OIDC flag items and discovery probe
// items to sec, returning the number of gaps found.
func oidcAPIServerItems(cfg runtimeConfig, ctx context.Context, client *kubernetes.Clientset, sec *hSection) int {
	gaps := 0
	cp1 := incrementIPv4(cfg.CPIPStart, 0)
	out, sshErr := vmSSH(cfg, cp1,
		`sudo grep -oE -- '--oidc-(issuer-url|client-id)=[^ ]+' `+
			`/etc/kubernetes/manifests/kube-apiserver.yaml 2>/dev/null || true`)

	if sshErr != nil {
		sec.items = append(sec.items, hItem{label: "kube-apiserver (SSH error)", status: hWarn, bar: -1})
		return gaps
	}

	issuerURL, clientID := oidcParseSSHOutput(out)
	if issuerURL == "" {
		sec.items = append(sec.items, hItem{label: "kube-apiserver", value: "OIDC not configured", status: hInfo, bar: -1})
		return gaps // optional: the admin certificate works without it
	}

	sec.items = append(sec.items, hItem{label: "kube-apiserver", value: "OIDC configured", status: hOK, bar: -1})
	sec.items = append(sec.items, hItem{label: "issuer URL", value: issuerURL, status: hInfo, sub: true, bar: -1})
	if clientID != "" {
		sec.items = append(sec.items, hItem{label: "client ID", value: clientID, status: hInfo, sub: true, bar: -1})
	}

	// Discovery endpoint — exec into the Authentik pod and fetch
	// localhost:9000 directly.
	_, nsCheckErr := client.CoreV1().Namespaces().Get(ctx, "authentik", metav1.GetOptions{})
	if nsCheckErr != nil {
		sec.items = append(sec.items, hItem{label: "OIDC discovery", value: "Authentik not installed", status: hWarn, sub: true, bar: -1})
		return gaps + 1
	}
	pyDisc := "import urllib.request,json;" +
		"r=urllib.request.urlopen('http://localhost:9000/application/o/kubernetes/.well-known/openid-configuration',timeout=5);" +
		"d=json.load(r);print(d.get('issuer',''))"
	discOut, discErr := kubectlRunTimeout(cfg, 10*time.Second,
		"exec", "-n", "authentik", "deploy/authentik-server", "--",
		"python", "-c", pyDisc)
	if discErr != nil || strings.TrimSpace(discOut) == "" {
		sec.items = append(sec.items, hItem{label: "OIDC discovery", value: "unreachable", status: hFail, sub: true, bar: -1})
		return gaps + 1
	}
	sec.items = append(sec.items, hItem{label: "OIDC discovery", value: "healthy", status: hOK, sub: true, bar: -1})
	return gaps
}

// oidcAuthentikPodItems appends Authentik pod-readiness items to sec.
func oidcAuthentikPodItems(ctx context.Context, client *kubernetes.Clientset, sec *hSection) {
	_, nsErr := client.CoreV1().Namespaces().Get(ctx, "authentik", metav1.GetOptions{})
	if nsErr != nil {
		sec.items = append(sec.items, hItem{label: "Authentik", value: "not installed", status: hInfo, bar: -1})
		return
	}
	pods, podErr := client.CoreV1().Pods("authentik").List(ctx, metav1.ListOptions{
		LabelSelector: "app.kubernetes.io/name=authentik",
	})
	ready, total := 0, 0
	if podErr == nil {
		total = len(pods.Items)
		for _, p := range pods.Items {
			allReady := len(p.Status.ContainerStatuses) > 0
			for _, cs := range p.Status.ContainerStatuses {
				if !cs.Ready {
					allReady = false
				}
			}
			if allReady {
				ready++
			}
		}
	}
	switch {
	case total == 0:
		sec.items = append(sec.items, hItem{label: "Authentik", value: "installed (no pods found)", status: hWarn, bar: -1})
	case ready == 0:
		sec.items = append(sec.items, hItem{label: "Authentik", value: fmt.Sprintf("0/%d pods ready", total), status: hWarn, bar: -1})
	default:
		sec.items = append(sec.items, hItem{label: "Authentik", value: fmt.Sprintf("%d/%d pods ready", ready, total), status: hOK, bar: -1})
	}
}

// ── check helpers ─────────────────────────────────────────────────────────────

func namespaceExists(ctx context.Context, client *kubernetes.Clientset, name string) bool {
	_, err := client.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	return err == nil
}

func cronjobExists(ctx context.Context, client *kubernetes.Clientset, namespace, name string) bool {
	_, err := client.BatchV1().CronJobs(namespace).Get(ctx, name, metav1.GetOptions{})
	return err == nil
}

func detectCNI(ctx context.Context, client *kubernetes.Clientset) string {
	candidates := []struct {
		ns    string
		label string
	}{
		{"cilium", "Cilium"},
		{"kube-system", ""}, // fallback — check for cilium/calico/flannel DaemonSets below
		{"calico-system", "Calico"},
		{"kube-flannel", "Flannel"},
	}
	for _, c := range candidates {
		if c.label == "" {
			continue
		}
		if _, err := client.CoreV1().Namespaces().Get(ctx, c.ns, metav1.GetOptions{}); err == nil {
			return c.label
		}
	}
	// fallback: probe DaemonSets in kube-system
	dsList, err := client.AppsV1().DaemonSets("kube-system").List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	for _, ds := range dsList.Items {
		switch {
		case strings.Contains(ds.Name, "cilium"):
			return "Cilium"
		case strings.Contains(ds.Name, "calico"):
			return "Calico"
		case strings.Contains(ds.Name, "flannel"), strings.Contains(ds.Name, "kube-flannel"):
			return "Flannel"
		}
	}
	return ""
}

// enforcesNetworkPolicies: Cilium and Calico do. Flannel only moves packets and
// ignores policies, unless the kube-network-policies controller runs with it.
func enforcesNetworkPolicies(ctx context.Context, client kubernetes.Interface, cni string) bool {
	if cni != "Flannel" {
		return true
	}
	sets, err := client.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return false
	}
	for _, ds := range sets.Items {
		for _, c := range ds.Spec.Template.Spec.Containers {
			if strings.Contains(c.Image, "network-policies") {
				return true
			}
		}
	}
	return false
}

func countNetworkPolicies(ctx context.Context, client *kubernetes.Clientset) int {
	list, err := client.NetworkingV1().NetworkPolicies("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0
	}
	return len(list.Items)
}

// runSecurityOverview prints the Security Overview as plain text (CLI entrypoint).
func runSecurityOverview(cfg runtimeConfig) error {
	data, err := gatherSecurityData(cfg)
	if err != nil {
		return err
	}
	fmt.Printf("Security Overview  %s\n", data.clusterName)
	fmt.Println(strings.Repeat("─", 60))
	for _, sec := range data.sections {
		fmt.Printf("\n%s\n", sec.title)
		for _, it := range sec.items {
			icon := "·"
			switch it.status {
			case hOK:
				icon = "✓"
			case hWarn:
				icon = "⚠"
			case hFail:
				icon = "✗"
			}
			indent := "  "
			if it.sub {
				indent = "      "
			}
			if it.value != "" {
				fmt.Printf("%s%s  %-44s  %s\n", indent, icon, it.label, it.value)
			} else {
				fmt.Printf("%s%s  %s\n", indent, icon, it.label)
			}
		}
	}
	fmt.Println("\n" + strings.Repeat("─", 60))
	if data.allOK {
		fmt.Printf("✓  %s — see SECURITY.md for the full baseline.\n", data.summary)
		return nil
	}
	fmt.Printf("⚠  %s — see SECURITY.md for the full baseline.\n", data.summary)
	return nil
}

// newestAge is written out, so that the app can translate it.
func newestAge(d time.Duration) string {
	switch {
	case d < 2*time.Hour:
		return fmt.Sprintf("the newest is %d minutes old", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("the newest is %d hours old", int(d.Hours()))
	default:
		return fmt.Sprintf("the newest is %d days old", int(d.Hours()/24))
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m securityUIModel) update(msg tea.Msg) (securityUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case menuTickMsg:
		m.spinFrame++
	case securityDataMsg:
		m.data = msg.data
		m.err = msg.err
		m.sub = securityViewing
		m.scroll = 0
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc", "backspace":
			m.backToMenu = true
			return m, nil
		}
		if m.sub == securityLoading {
			return m, nil
		}
		return m.handleSecurityScrollKey(msg)
	}
	return m, nil
}

func (m securityUIModel) handleSecurityScrollKey(msg tea.KeyMsg) (securityUIModel, tea.Cmd) {
	inner := m.innerWidth()
	lines := m.buildLines(inner)
	total := len(lines)
	vis := m.visLines()
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "up", "k":
		if m.scroll > 0 {
			m.scroll--
		}
	case "down", "j":
		if m.scroll < maxScroll {
			m.scroll++
		}
	case "g", "home":
		m.scroll = 0
	case "G", "end":
		m.scroll = maxScroll
	case "pgup":
		m.scroll -= vis
		if m.scroll < 0 {
			m.scroll = 0
		}
	case "pgdown":
		m.scroll += vis
		if m.scroll > maxScroll {
			m.scroll = maxScroll
		}
	case "r":
		m.sub = securityLoading
		m.scroll = 0
		return m, m.loadCmd()
	}
	return m, nil
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m securityUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m securityUIModel) visLines() int {
	h := m.height
	if h < 10 {
		h = 10
	}
	v := h - 5
	if v < 1 {
		v = 1
	}
	return v
}

func (m securityUIModel) buildLines(inner int) []string {
	var lines []string
	div := hlDivSt.Render(strings.Repeat("─", inner))

	// ── header ───────────────────────────────────────────────────────────────
	titleR := hlTitleSt.Render("Security Overview")
	clusterR := hlMutedSt.Render(m.data.clusterName)
	var badge string
	if m.data.allOK {
		badge = hlOKSt.Bold(true).Render("✓  " + m.data.summary)
	} else {
		badge = hlWarnSt.Bold(true).Render("⚠  " + m.data.summary)
	}
	gap := inner - visW(titleR) - visW(clusterR) - visW(badge) - 4
	if gap < 1 {
		gap = 1
	}
	lines = append(lines, "")
	lines = append(lines, "  "+titleR+"  "+clusterR+strings.Repeat(" ", gap)+badge)
	lines = append(lines, "  "+div)
	lines = append(lines, "")
	lines = append(lines, "  "+hlMutedSt.Render("Full baseline doc → SECURITY.md (repo root · GitHub → Security tab)"))

	// ── sections ─────────────────────────────────────────────────────────────
	for _, sec := range m.data.sections {
		lines = append(lines, "")
		lines = append(lines, hlSectionHeader(sec.title, sec.summary, inner))
		for _, item := range sec.items {
			st := hlStatusStyle(item.status)
			icon := st.Render(hlStatusIcon(item.status))
			indent := "    "
			if item.sub {
				indent = "        "
			}
			var row string
			switch {
			case item.value != "":
				lbl := hlLblSt.Render(fmt.Sprintf("%-44s", item.label))
				val := hlValSt.Render(item.value)
				row = indent + icon + "  " + lbl + "  " + val
			default:
				row = indent + icon + "  " + hlLblSt.Render(item.label)
			}
			lines = append(lines, row)
		}
	}

	if m.err != nil {
		lines = append(lines, "")
		lines = append(lines, "  "+hlFailSt.Render("error: "+m.err.Error()))
	}

	lines = append(lines, "")
	return lines
}

func (m securityUIModel) view() string {
	h := m.height
	if h < 10 {
		h = 10
	}

	if m.sub == securityLoading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])
		line := spin + "  " + hlLblSt.Render("Running security checks…")
		var sb strings.Builder
		for i := 0; i < h/2-1; i++ {
			sb.WriteByte('\n')
		}
		sb.WriteString("  " + line)
		return sb.String()
	}

	inner := m.innerWidth()
	lines := m.buildLines(inner)
	total := len(lines)
	vis := m.visLines()

	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.scroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	end := scroll + vis
	if end > total {
		end = total
	}

	var sb strings.Builder
	sb.WriteByte('\n')
	for _, line := range lines[scroll:end] {
		sb.WriteString(line + "\n")
	}
	for i := end - scroll; i < vis; i++ {
		sb.WriteByte('\n')
	}

	scrollInfo := hlMutedSt.Render(fmt.Sprintf("[%d/%d]", scroll+1, total))
	hint := hlHintSt.Render("↑↓ / j k  scroll    g G  top/end    r  refresh    esc  back")
	hintGap := inner - visW(hint) - visW(scrollInfo) + 2
	if hintGap < 1 {
		hintGap = 1
	}
	sb.WriteString("\n")
	sb.WriteString("  " + hint + strings.Repeat(" ", hintGap) + scrollInfo + "\n")

	return sb.String()
}
