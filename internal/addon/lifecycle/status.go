package lifecycle

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// httpClientFastTimeout is for lightweight health checks and version lookups.
const httpClientFastTimeout = 8 * time.Second

// HelmRow holds one Helm release row as parsed from secrets.
type HelmRow struct {
	Release string `json:"release"`
	NS      string `json:"namespace"`
	Chart   string `json:"chart"`
	Version string `json:"version"`
}

// HelmVersionChartInfo holds per-chart data needed to look up the latest version.
type HelmVersionChartInfo struct {
	AddonName, ChartName, Installed string
}

// helmVersionFetchResult carries the addon→latest-version map from a single goroutine.
type helmVersionFetchResult struct{ data map[string]string }

// HelmIndexEntry is a single entry in a Helm repo index.yaml.
type HelmIndexEntry struct {
	Version string `yaml:"version"`
}

// FetchAddonStatus returns the status of all known addons without printing anything.
func FetchAddonStatus(cfg core.Config) ([]addonpkg.Row, error) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	helmRows := CollectHelmRowsFromSecrets(ctx, client)
	nsSet := CollectNamespaces(ctx, client)
	svcSet := CollectServicesInNS(ctx, client, "kube-system")

	all := make([]addonpkg.Row, 0, len(addonpkg.Names))
	for _, a := range addonpkg.Names {
		all = append(all, ResolveAddonRow(a, helmRows, nsSet, svcSet))
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all, nil
}

// ResolveAddonRow determines the Row for a single addon name given pre-fetched cluster state.
func ResolveAddonRow(a string, helmRows []HelmRow, nsSet, svcSet map[string]bool) addonpkg.Row {
	if rel, ns, ok := AddonHelmInfo(a); ok {
		return resolveHelmAddonRow(a, rel, ns, helmRows, nsSet)
	}
	if svcName, svcNS, ok := addonServiceInfo(a); ok {
		return resolveServiceAddonRow(a, svcName, svcNS, svcSet)
	}
	ns := addonNamespace(a)
	if ns == "" {
		return addonpkg.Row{Name: a, Status: "n/a"}
	}
	if nsSet[ns] {
		return addonpkg.Row{Name: a, Status: "installed", Chart: "(manifest)", Namespace: ns}
	}
	return addonpkg.Row{Name: a, Status: "not installed"}
}

func resolveHelmAddonRow(a, rel, ns string, helmRows []HelmRow, nsSet map[string]bool) addonpkg.Row {
	if hr, found := findHelmRelease(helmRows, rel, ns); found {
		return addonpkg.Row{Name: a, Status: "installed", Chart: hr.Chart, Namespace: hr.NS, InstalledVersion: hr.Version}
	}
	if manifestFallbackForHelmMissing(a) && nsSet[ns] {
		return addonpkg.Row{Name: a, Status: "installed", Chart: "(manifest)", Namespace: ns}
	}
	return addonpkg.Row{Name: a, Status: "not installed"}
}

func resolveServiceAddonRow(a, svcName, svcNS string, svcSet map[string]bool) addonpkg.Row {
	var present bool
	if svcNS == "kube-system" {
		present = svcSet[svcName]
	}
	if present {
		return addonpkg.Row{Name: a, Status: "installed", Chart: "(manifest)", Namespace: svcNS}
	}
	return addonpkg.Row{Name: a, Status: "not installed"}
}

// FetchLatestHelmVersions fetches the latest chart version for each installed helm addon.
func FetchLatestHelmVersions(deps *Deps, rows []addonpkg.Row) map[string]string {
	repoCharts, ociCharts := buildHelmVersionChartMaps(rows)

	hc := &http.Client{Timeout: httpClientFastTimeout}
	resultCh := make(chan helmVersionFetchResult, len(repoCharts)+len(ociCharts))

	for repoURL, charts := range repoCharts {
		go fetchHelmRepoVersions(deps, hc, repoURL, charts, resultCh)
	}
	for _, ci := range ociCharts {
		go fetchOCIVersions(deps, ci, resultCh)
	}

	result := map[string]string{}
	for i := 0; i < len(repoCharts)+len(ociCharts); i++ {
		fr := <-resultCh
		for k, v := range fr.data {
			result[k] = v
		}
	}
	return result
}

func buildHelmVersionChartMaps(rows []addonpkg.Row) (map[string][]HelmVersionChartInfo, map[string]HelmVersionChartInfo) {
	repoCharts := map[string][]HelmVersionChartInfo{}
	ociCharts := map[string]HelmVersionChartInfo{}
	for _, row := range rows {
		if row.Status != "installed" || row.InstalledVersion == "" {
			continue
		}
		ref := ChartRefForAddon(row.Name)
		if ref == "" {
			continue
		}
		if strings.HasPrefix(ref, "oci://") {
			ociCharts[row.Name] = HelmVersionChartInfo{AddonName: row.Name, ChartName: ref, Installed: row.InstalledVersion}
			continue
		}
		parts := strings.SplitN(ref, "/", 2)
		if len(parts) != 2 {
			continue
		}
		repoAlias, chartName := parts[0], parts[1]
		repoURL := addonpkg.HelmRepoURLs[repoAlias]
		if repoURL == "" {
			continue
		}
		repoCharts[repoURL] = append(repoCharts[repoURL], HelmVersionChartInfo{AddonName: row.Name, ChartName: chartName, Installed: row.InstalledVersion})
	}
	return repoCharts, ociCharts
}

func fetchHelmRepoVersions(deps *Deps, hc *http.Client, repoURL string, charts []HelmVersionChartInfo, resultCh chan<- helmVersionFetchResult) {
	fr := helmVersionFetchResult{data: map[string]string{}}
	indexURL := strings.TrimRight(repoURL, "/") + "/index.yaml"
	resp, err := hc.Get(indexURL)
	if err != nil {
		resultCh <- fr
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 {
		resultCh <- fr
		return
	}
	// Parse index.yaml with a minimal struct — use json-tagged fields via yaml.Unmarshal.
	var idx struct {
		Entries map[string][]struct {
			Version string `yaml:"version"`
		} `yaml:"entries"`
	}
	if err := yaml.Unmarshal(body, &idx); err != nil {
		resultCh <- fr
		return
	}
	for _, ci := range charts {
		entries := idx.Entries[ci.ChartName]
		if len(entries) == 0 {
			continue
		}
		versions := make([]string, 0, len(entries))
		for _, e := range entries {
			versions = append(versions, e.Version)
		}
		if latest := deps.PickLatestChartVersion(versions, ci.Installed); latest != "" {
			fr.data[ci.AddonName] = latest
		}
	}
	resultCh <- fr
}

func fetchOCIVersions(deps *Deps, ci HelmVersionChartInfo, resultCh chan<- helmVersionFetchResult) {
	fr := helmVersionFetchResult{data: map[string]string{}}
	tags, err := deps.FetchOCIChartTags(ci.ChartName)
	if err == nil {
		if latest := deps.PickLatestChartVersion(tags, ci.Installed); latest != "" {
			fr.data[ci.AddonName] = latest
		}
	}
	resultCh <- fr
}

// RunAddonList prints the addon status table or JSON to stdout.
func RunAddonList(cfg core.Config, asJSON bool) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	helmRows := CollectHelmRowsFromSecrets(ctx, client)
	nsSet := CollectNamespaces(ctx, client)
	svcSet := CollectServicesInNS(ctx, client, "kube-system")

	installed, notInstalled := ClassifyAddonsForList(helmRows, nsSet, svcSet)
	sort.Slice(installed, func(i, j int) bool { return installed[i].Name < installed[j].Name })
	sort.Slice(notInstalled, func(i, j int) bool { return notInstalled[i].Name < notInstalled[j].Name })

	if asJSON {
		return printAddonListJSON(cfg, installed, notInstalled)
	}
	PrintAddonListTable(cfg, installed, notInstalled)
	return nil
}

// ClassifyAddonsForList splits all known addons into installed and not-installed
// slices. It uses ResolveAddonRow, the same rules as FetchAddonStatus, so
// `addon list` agrees with the TUI and audit — in particular, addons living in
// a shared namespace (hubble-ui in kube-system) are detected by their Service,
// not by the namespace existing.
func ClassifyAddonsForList(helmRows []HelmRow, nsSet, svcSet map[string]bool) (installed, notInstalled []addonpkg.Row) {
	installed = make([]addonpkg.Row, 0, len(addonpkg.Names))
	notInstalled = make([]addonpkg.Row, 0, len(addonpkg.Names))
	for _, a := range addonpkg.Names {
		row := ResolveAddonRow(a, helmRows, nsSet, svcSet)
		if row.Status == "installed" {
			installed = append(installed, row)
		} else {
			notInstalled = append(notInstalled, row)
		}
	}
	return installed, notInstalled
}

func printAddonListJSON(cfg core.Config, installed, notInstalled []addonpkg.Row) error {
	payload := map[string]any{
		"cluster":       cfg.ClusterName,
		"installed":     installed,
		"not_installed": notInstalled,
	}
	enc, _ := json.MarshalIndent(payload, "", "  ")
	fmt.Println(string(enc))
	return nil
}

// PrintAddonListTable prints the addon status table to stdout.
func PrintAddonListTable(cfg core.Config, installed, notInstalled []addonpkg.Row) {
	fmt.Printf("Addon status: %s\n\n", cfg.ClusterName)
	fmt.Printf("  %-16s %-14s %-32s %s\n", "ADDON", "STATUS", "CHART", "NAMESPACE")
	fmt.Printf("  %-16s %-14s %-32s %s\n", "-----", "------", "-----", "---------")
	for _, row := range installed {
		fmt.Printf("  %-16s %-14s %-32s %s\n", row.Name, row.Status, row.Chart, row.Namespace)
	}
	if len(notInstalled) > 0 {
		fmt.Println()
		for _, row := range notInstalled {
			fmt.Printf("  %-16s %-14s\n", row.Name, row.Status)
		}
	}
	fmt.Println()
}

// CollectHelmRowsFromSecrets reads all Helm release secrets across all namespaces.
func CollectHelmRowsFromSecrets(ctx context.Context, client *kubernetes.Clientset) []HelmRow {
	rows := make([]HelmRow, 0, 32)
	nsList, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return rows
	}
	seen := map[string]bool{}
	for _, ns := range nsList.Items {
		secrets, err := client.CoreV1().Secrets(ns.Name).List(ctx, metav1.ListOptions{
			LabelSelector: "owner=helm",
		})
		if err != nil {
			continue
		}
		for _, s := range secrets.Items {
			rel := parseHelmReleaseNameFromSecret(s.Name)
			if rel == "" {
				continue
			}
			key := rel + "|" + ns.Name
			if seen[key] {
				continue
			}
			seen[key] = true
			chartName, chartVersion := helmChartInfoFromSecret(s)
			chart := chartName
			if chartName != "" && chartVersion != "" {
				chart = chartName + "-" + chartVersion
			}
			if chart == "" {
				chart = "(helm)"
			}
			rows = append(rows, HelmRow{
				Release: rel,
				NS:      ns.Name,
				Chart:   chart,
				Version: chartVersion,
			})
		}
	}
	return rows
}

// CollectServicesInNS returns a set of service names in the given namespace.
func CollectServicesInNS(ctx context.Context, client *kubernetes.Clientset, ns string) map[string]bool {
	out := map[string]bool{}
	list, err := client.CoreV1().Services(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return out
	}
	for _, svc := range list.Items {
		out[svc.Name] = true
	}
	return out
}

// CollectNamespaces returns a set of all namespace names in the cluster.
func CollectNamespaces(ctx context.Context, client *kubernetes.Clientset) map[string]bool {
	out := map[string]bool{}
	nsList, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return out
	}
	for _, ns := range nsList.Items {
		out[ns.Name] = true
	}
	return out
}

func helmChartInfoFromSecret(s corev1.Secret) (name, version string) {
	raw := s.Data["release"]
	if len(raw) == 0 {
		return "", ""
	}
	decoded, err := base64.StdEncoding.DecodeString(string(raw))
	if err != nil {
		return "", ""
	}
	payload := decoded
	if len(decoded) >= 2 && decoded[0] == 0x1f && decoded[1] == 0x8b {
		gr, err := gzip.NewReader(bytes.NewReader(decoded))
		if err != nil {
			return "", ""
		}
		defer gr.Close()
		unzipped, err := io.ReadAll(gr)
		if err != nil {
			return "", ""
		}
		payload = unzipped
	}
	var rel struct {
		Chart struct {
			Metadata struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"metadata"`
		} `json:"chart"`
	}
	if err := json.Unmarshal(payload, &rel); err != nil {
		return "", ""
	}
	return rel.Chart.Metadata.Name, rel.Chart.Metadata.Version
}

func findHelmRelease(rows []HelmRow, release, ns string) (HelmRow, bool) {
	for _, r := range rows {
		if r.Release == release && r.NS == ns {
			return r, true
		}
	}
	return HelmRow{}, false
}

func parseHelmReleaseNameFromSecret(name string) string {
	const prefix = "sh.helm.release.v1."
	if !strings.HasPrefix(name, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(name, prefix)
	if idx := strings.LastIndex(rest, ".v"); idx >= 0 {
		return rest[:idx]
	}
	return ""
}
