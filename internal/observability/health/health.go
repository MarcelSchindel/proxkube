// Package health provides Kubernetes cluster health-checking utilities
// shared between the CLI and TUI layers of proxkube.
package health

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// APIServerHealthy reports whether the kube-apiserver /healthz endpoint
// returns a 2xx response. It skips TLS verification because this is used as a
// lightweight connectivity probe, not as a security gate.
func APIServerHealthy(ctx context.Context, host string, fastTimeout http.RoundTripper) bool {
	client := http.Client{
		Transport: fastTimeout,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(host, "/")+"/healthz", nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// InsecureTransport returns an http.RoundTripper that skips TLS verification.
// Intended for health-probe use only — not for sensitive requests.
func InsecureTransport() http.RoundTripper {
	return &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // health probe only
	}
}

// KyvernoSummary queries PolicyReports in the cluster and aggregates pass,
// fail, warn counts together with the number of reports found.
func KyvernoSummary(ctx context.Context, restCfg *rest.Config) (pass, fail, warn, reports int, err error) {
	dc, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	gvr := schema.GroupVersionResource{Group: "wgpolicyk8s.io", Version: "v1alpha2", Resource: "policyreports"}
	list, err := dc.Resource(gvr).Namespace("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, 0, 0, 0, err
	}
	for _, it := range list.Items {
		p, _, _ := unstructured.NestedInt64(it.Object, "summary", "pass")
		f, _, _ := unstructured.NestedInt64(it.Object, "summary", "fail")
		w, _, _ := unstructured.NestedInt64(it.Object, "summary", "warn")
		pass += int(p)
		fail += int(f)
		warn += int(w)
		reports++
	}
	return pass, fail, warn, reports, nil
}

// KyvernoInstalled reports whether the "kyverno" namespace exists in the
// cluster, which is the canonical signal that Kyverno is present.
func KyvernoInstalled(ctx context.Context, client *kubernetes.Clientset) bool {
	_, err := client.CoreV1().Namespaces().Get(ctx, "kyverno", metav1.GetOptions{})
	return err == nil
}

// KyvernoSummaryLine formats a Kyverno summary as a human-readable string.
// Returns an empty string when there are no policy reports yet.
func KyvernoSummaryLine(pass, fail, warn, reports int) string {
	switch {
	case reports == 0:
		return "No PolicyReports yet (background scan pending)"
	case fail > 0:
		return fmt.Sprintf("⚠  %d violation(s)  %d passed · %d warned · %d reports", fail, pass, warn, reports)
	case warn > 0:
		return fmt.Sprintf("⚠  %d warning(s)  %d passed · %d reports", warn, pass, reports)
	default:
		return fmt.Sprintf("✓  No violations  %d rules passed · %d reports", pass, reports)
	}
}
