// Package k8s provides Kubernetes client helpers that complement the core
// clientset from internal/core. Heavy-weight operations (SPDY exec, TLS cert
// inspection) live here so cmd/proxkube stays thin.
package k8s

import (
	"context"
	"crypto/tls"
	"math"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"k8s.io/client-go/tools/clientcmd"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// ServerVersion returns the Kubernetes API server's git version string
// (e.g. "v1.30.1") by querying the discovery endpoint.
func ServerVersion(cfg core.Config) (string, error) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return "", err
	}
	_, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	v, err := client.Discovery().ServerVersion()
	if err != nil {
		return "", err
	}
	return v.GitVersion, nil
}

// APIServerCertExpiry inspects the TLS certificate presented by the Kubernetes
// API server and returns the days remaining until the soonest-expiring cert,
// its subject CN, and whether the check succeeded.  A failed check returns
// ok=false rather than an error so callers can treat it as "unknown".
func APIServerCertExpiry(cfg core.Config) (days int, subject string, ok bool) {
	kubeconfig := filepath.Clean(cfg.KubeconfigPath)
	restCfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return 0, "", false
	}
	u, err := url.Parse(restCfg.Host)
	if err != nil || u.Host == "" {
		return 0, "", false
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":443"
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", host, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec — only reading presented cert metadata
	})
	if err != nil {
		return 0, "", false
	}
	defer conn.Close()
	state := conn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return 0, "", false
	}
	soonest := state.PeerCertificates[0]
	for _, c := range state.PeerCertificates[1:] {
		if c.NotAfter.Before(soonest.NotAfter) {
			soonest = c
		}
	}
	remaining := time.Until(soonest.NotAfter).Hours() / 24
	d := int(math.Floor(remaining))
	if d < 0 {
		d = 0
	}
	sub := strings.TrimSpace(soonest.Subject.CommonName)
	if sub == "" {
		sub = strings.TrimSpace(soonest.Subject.String())
	}
	return d, sub, true
}
