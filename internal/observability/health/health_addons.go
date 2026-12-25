package health

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// restHTTPClientFor wraps rest.HTTPClientFor so the package has a single
// injection point and tests can stub it if needed.
func restHTTPClientFor(cfg *rest.Config) (*http.Client, error) {
	return rest.HTTPClientFor(cfg)
}

// AddonExposure mirrors addon.ExposureMode so callers of this package do not
// need to import internal/addon directly.
type AddonExposure = addon.ExposureMode

const (
	ExposurePublic  AddonExposure = addon.ExposurePublic
	ExposureTailnet AddonExposure = addon.ExposureTailnet
)

// SvcProbe describes how to reach an addon's backend service via the
// apiserver's /services/{svc}/proxy endpoint.
type SvcProbe struct {
	Service string // explicit service name; if empty, auto-discover in NS
	Port    string // port name or number; if empty, first TCP HTTP-ish port
	Path    string // request path (leading slash)
	Scheme  string // "http" (default) or "https"
	Min     int    // acceptable status-code range
	Max     int
}

// AddonCheck holds the per-addon configuration needed to run a health probe.
type AddonCheck struct {
	Label       string
	Addon       string
	NS          string
	URL         string
	Probe       *SvcProbe
	ForwardAuth bool
	IsCronJob   bool // true for addons backed by a CronJob (no long-running pods)
	Category    string
	Exposure    AddonExposure
}

// AddonItem is a single row in the addon health table.
type AddonItem struct {
	Label string
	Pods  string
	HTTP  string
	URL   string
	OK    bool
}

// AddonCat groups addon health items by category.
type AddonCat struct {
	Name  string
	Items []AddonItem
}

// AddonRawResult holds the raw probe results for one addon before grouping.
type AddonRawResult struct {
	Check AddonCheck
	Pods  string
	HTTP  string
	OK    bool
}

// PodsStatus returns a short PODS-column string and whether the workload looks
// healthy. CronJob-backed addons have no long-running pods; when every pod in
// the namespace has Succeeded and none Failed, "cron" is returned (healthy).
func PodsStatus(ctx context.Context, client kubernetes.Interface, ns string, isCronJob bool) (string, bool) {
	podCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pods, err := client.CoreV1().Pods(ns).List(podCtx, metav1.ListOptions{})
	if err != nil {
		return "?/?", false
	}
	total, ready, succeeded, failed := 0, 0, 0, 0
	for _, p := range pods.Items {
		switch p.Status.Phase {
		case corev1.PodSucceeded:
			succeeded++
			continue
		case corev1.PodFailed:
			failed++
			continue
		}
		total++
		allReady := true
		for _, cs := range p.Status.ContainerStatuses {
			if !cs.Ready {
				allReady = false
				break
			}
		}
		if p.Status.Phase == corev1.PodRunning && allReady {
			ready++
		}
	}
	if total == 0 && failed == 0 && succeeded > 0 {
		return "cron", true
	}
	// CronJob-backed addon with no pods at all: check that the CronJob exists.
	if isCronJob && total == 0 && failed == 0 && succeeded == 0 {
		cjCtx, cjCancel := context.WithTimeout(ctx, 5*time.Second)
		defer cjCancel()
		cjs, err := client.BatchV1().CronJobs(ns).List(cjCtx, metav1.ListOptions{})
		if err == nil && len(cjs.Items) > 0 {
			return "cron", true
		}
		return "0/0", false
	}
	return fmt.Sprintf("%d/%d", ready, total), total > 0 && ready == total
}

// RunProbes fans out health probes for all active addons with bounded
// concurrency (8 goroutines) and returns results in the same order as active.
func RunProbes(ctx context.Context, client *kubernetes.Clientset, httpClient *http.Client, apiHost, traefikNS string, active []AddonCheck) []AddonRawResult {
	rows := make([]AddonRawResult, len(active))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, c := range active {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, c AddonCheck) {
			defer wg.Done()
			defer func() { <-sem }()
			pods, podsOK := PodsStatus(ctx, client, c.NS, c.IsCronJob)
			httpCode, urlOK := ProbeHTTP(ctx, httpClient, apiHost, traefikNS, c)
			rows[i] = AddonRawResult{c, pods, httpCode, podsOK && urlOK}
		}(i, c)
	}
	wg.Wait()
	return rows
}

// ProbeHTTP executes the appropriate HTTP probe for one addon check and
// returns (httpCode, urlOK).
func ProbeHTTP(ctx context.Context, httpClient *http.Client, apiHost, traefikNS string, c AddonCheck) (string, bool) {
	switch {
	case c.ForwardAuth:
		return "FwdAuth", true
	case c.Exposure == ExposureTailnet:
		return "tailnet", true
	case c.Exposure == ExposurePublic && c.URL != "" && httpClient != nil:
		code := ProbePublicViaTraefik(ctx, httpClient, apiHost, traefikNS, c.URL)
		return code, PublicHTTPOK(code)
	case c.Probe != nil && httpClient != nil:
		code := ProbeSvcHTTP(ctx, httpClient, apiHost, c.NS, c.Probe)
		ok := HTTPInRange(code, c.Probe.Min, c.Probe.Max) && code != "000" && code != ""
		if code == "" {
			code = "—"
		}
		return code, ok
	default:
		return "—", true
	}
}

// ProbeSvcHTTP hits the apiserver service-proxy for the given addon's
// backend service and returns the HTTP status code as a string.
// "000" means the probe itself failed (transport error or timeout).
func ProbeSvcHTTP(ctx context.Context, client *http.Client, apiHost, ns string, p *SvcProbe) string {
	if p == nil || p.Service == "" {
		return "000"
	}
	path := p.Path
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	svcRef := p.Service
	if p.Port != "" {
		svcRef = fmt.Sprintf("%s:%s", p.Service, p.Port)
	}
	if p.Scheme == "https" {
		svcRef = "https:" + svcRef
	}
	probeURL := fmt.Sprintf("%s/api/v1/namespaces/%s/services/%s/proxy%s",
		apiHost, ns, svcRef, path)

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		return "000"
	}
	resp, err := client.Do(req)
	if err != nil {
		return "000"
	}
	defer resp.Body.Close()
	return fmt.Sprintf("%d", resp.StatusCode)
}

// ProbePublicViaTraefik probes a public-exposed addon by routing the request
// through the Kubernetes apiserver's service-proxy to Traefik's HTTPS
// entrypoint (websecure) with a Host header set to the addon's real public
// hostname. Redirects are NOT followed.
func ProbePublicViaTraefik(ctx context.Context, apiClient *http.Client, apiHost, traefikNS, publicURL string) string {
	if apiClient == nil || apiHost == "" || traefikNS == "" {
		return "000"
	}
	u, err := url.Parse(publicURL)
	if err != nil || u.Host == "" {
		return "000"
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	probeURL := fmt.Sprintf("%s/api/v1/namespaces/%s/services/https:traefik:websecure/proxy%s", apiHost, traefikNS, path)
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		return "000"
	}
	req.Host = u.Host
	req.Header.Set("X-Forwarded-Host", u.Host)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("User-Agent", "proxkube-health/1.0")
	noRedirect := &http.Client{
		Transport: apiClient.Transport,
		Timeout:   apiClient.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		return "000"
	}
	defer resp.Body.Close()
	return fmt.Sprintf("%d", resp.StatusCode)
}

// PublicHTTPOK treats any 1xx–4xx response as evidence the stack is routing
// correctly. Only 5xx and "000" are failures.
func PublicHTTPOK(code string) bool {
	if code == "" || code == "000" {
		return false
	}
	n := 0
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
		n = n*10 + int(r-'0')
	}
	return n >= 100 && n < 500
}

// HTTPInRange reports whether the status code string falls within [lo, hi].
func HTTPInRange(code string, lo, hi int) bool {
	if code == "" || code == "000" {
		return false
	}
	n := 0
	for _, r := range code {
		n = n*10 + int(r-'0')
	}
	return n >= lo && n <= hi
}

// Truncate truncates s to at most n bytes.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// EnvString looks up key in cfg.RawEnv; returns "" when the map is nil.
// cfg must expose a RawEnv map[string]string field. Because this package
// cannot import core directly (circular deps), callers pass the map.
func EnvString(rawEnv map[string]string, key string) string {
	if rawEnv == nil {
		return ""
	}
	return rawEnv[key]
}

// EnvBool parses a boolean env variable from rawEnv with a default fallback.
func EnvBool(rawEnv map[string]string, key string, def bool) bool {
	v := strings.TrimSpace(EnvString(rawEnv, key))
	if v == "" {
		return def
	}
	return strings.EqualFold(v, "true")
}

// BuildHTTPClient constructs an authenticated HTTP client for apiserver
// service-proxy requests using the kubeconfig at the given path.
// Returns (nil, "") if the kubeconfig is unavailable or the REST client cannot
// be built.
func BuildHTTPClient(kubeconfigPath string) (*http.Client, string) {
	restCfg, err := clientcmd.BuildConfigFromFlags("", kubeconfigPath)
	if err != nil {
		return nil, ""
	}
	hc, err := restHTTPClientFor(restCfg)
	if err != nil {
		return nil, ""
	}
	return hc, strings.TrimRight(restCfg.Host, "/")
}

// ResolveProbe returns the SvcProbe for a named addon, or nil if no
// service-proxy probe is needed for that addon.
func ResolveProbe(name string, reachable func(svc, port, path string) *SvcProbe) *SvcProbe {
	switch name {
	case "traefik":
		// Traefik probe is conditional on the dashboard env flag; the caller
		// must handle this case and pass reachable(…) only when enabled.
		return nil
	case "authentik":
		return reachable("authentik-server", "http", "/")
	case "vault":
		return &SvcProbe{Service: "vault", Port: "http", Path: "/v1/sys/health", Scheme: "http", Min: 200, Max: 599}
	case "monitoring":
		return reachable("monitoring-grafana", "http-web", "/api/health")
	case "gitea":
		return reachable("gitea-http", "http", "/")
	case "woodpecker":
		return reachable("woodpecker-server", "http", "/")
	case "harbor":
		return reachable("harbor", "", "/api/v2.0/health")
	case "headlamp":
		return reachable("headlamp", "http", "/")
	case "argocd":
		return reachable("argocd-server", "http", "/healthz")
	case "uptime-kuma":
		return reachable("uptime-kuma", "", "/")
	case "mobile":
		return reachable("proxkube-mobile", "http", "/healthz")
	case "vaultwarden":
		return reachable("vaultwarden", "http", "/alive")
	}
	return nil
}

// GroupByCategory groups raw probe results into ordered AddonCat slices.
func GroupByCategory(rows []AddonRawResult) []AddonCat {
	categoryOrder := []string{"Infrastructure", "Storage", "Security", "Observability", "GitOps & Dev", "Apps"}
	byCategory := map[string][]AddonRawResult{}
	for _, r := range rows {
		byCategory[r.Check.Category] = append(byCategory[r.Check.Category], r)
	}
	var cats []AddonCat
	for _, cat := range categoryOrder {
		rs, ok := byCategory[cat]
		if !ok {
			continue
		}
		sort.SliceStable(rs, func(i, j int) bool {
			return (rs[i].Check.URL != "") && (rs[j].Check.URL == "")
		})
		var items []AddonItem
		for _, r := range rs {
			items = append(items, AddonItem{
				Label: r.Check.Label,
				Pods:  r.Pods,
				HTTP:  r.HTTP,
				URL:   r.Check.URL,
				OK:    r.OK,
			})
		}
		cats = append(cats, AddonCat{Name: cat, Items: items})
	}
	return cats
}
