// Package ingress gathers Kubernetes Ingress resources and resolves TLS
// certificate metadata for each host rule.
package ingress

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"sort"
	"strings"
	"time"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Row holds the resolved metadata for a single Ingress host rule.
type Row struct {
	Namespace  string
	Name       string
	Host       string
	TLS        bool
	CertExpiry time.Time
	CertKnown  bool
	DaysLeft   int
	Issuer     string
}

// Data is the result of a GatherIngresses call.
type Data struct {
	Rows []Row
}

// GatherIngresses lists all Ingress resources in the cluster and resolves TLS
// certificate information for each host rule.
func GatherIngresses(cfg core.Config) (Data, error) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return Data{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	list, err := client.NetworkingV1().Ingresses("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return Data{}, err
	}

	// Traefik default-TLSStore fallback: in wildcard-DNS-01 mode proxkube leaves
	// spec.tls empty on per-addon Ingresses and terminates TLS via Traefik's
	// default TLSStore, which points at traefik/wildcard-tls. Load it once so
	// the overview can still report expiry/issuer for those Ingresses.
	defExpiry, defIssuer, defOK := parseCertFromSecret(ctx, client, "traefik", "wildcard-tls")

	var rows []Row
	for _, ing := range list.Items {
		rows = append(rows, buildIngressRows(ctx, client, ing, defExpiry, defIssuer, defOK)...)
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Namespace != rows[j].Namespace {
			return rows[i].Namespace < rows[j].Namespace
		}
		return rows[i].Host < rows[j].Host
	})
	return Data{Rows: rows}, nil
}

// ingressTLSMaps extracts host→bool and host→secretName maps from an Ingress spec.
func ingressTLSMaps(ing networkingv1.Ingress) (tlsHosts map[string]bool, secretForHost map[string]string) {
	tlsHosts = map[string]bool{}
	secretForHost = map[string]string{}
	for _, tls := range ing.Spec.TLS {
		for _, h := range tls.Hosts {
			tlsHosts[h] = true
			secretForHost[h] = tls.SecretName
		}
		if len(tls.Hosts) == 0 && tls.SecretName != "" {
			secretForHost["*"] = tls.SecretName
		}
	}
	return
}

// buildIngressRow constructs a single Row, resolving TLS cert info.
func buildIngressRow(ctx context.Context, client *kubernetes.Clientset, ing networkingv1.Ingress, host string, tlsHosts map[string]bool, secretForHost map[string]string, defExpiry time.Time, defIssuer string, defOK bool) Row {
	hasExplicitTLS := tlsHosts[host] || tlsHosts["*"] || len(ing.Spec.TLS) > 0
	row := Row{
		Namespace: ing.Namespace,
		Name:      ing.Name,
		Host:      host,
		TLS:       hasExplicitTLS || defOK,
	}
	secName := secretForHost[host]
	if secName == "" {
		secName = secretForHost["*"]
	}
	switch {
	case secName != "":
		expiry, issuer, ok := parseCertFromSecret(ctx, client, ing.Namespace, secName)
		if ok {
			row.CertExpiry = expiry
			row.CertKnown = true
			row.DaysLeft = int(time.Until(expiry).Hours() / 24)
			row.Issuer = issuer
		}
	case !hasExplicitTLS && defOK:
		row.CertExpiry = defExpiry
		row.CertKnown = true
		row.DaysLeft = int(time.Until(defExpiry).Hours() / 24)
		row.Issuer = defIssuer
	}
	return row
}

// buildIngressRows returns one row per host rule (or one "—" row if no rules).
func buildIngressRows(ctx context.Context, client *kubernetes.Clientset, ing networkingv1.Ingress, defExpiry time.Time, defIssuer string, defOK bool) []Row {
	tlsHosts, secretForHost := ingressTLSMaps(ing)
	if len(ing.Spec.Rules) == 0 {
		return []Row{buildIngressRow(ctx, client, ing, "—", tlsHosts, secretForHost, defExpiry, defIssuer, defOK)}
	}
	rows := make([]Row, 0, len(ing.Spec.Rules))
	for _, rule := range ing.Spec.Rules {
		h := rule.Host
		if h == "" {
			h = "*"
		}
		rows = append(rows, buildIngressRow(ctx, client, ing, h, tlsHosts, secretForHost, defExpiry, defIssuer, defOK))
	}
	return rows
}

func parseCertFromSecret(ctx context.Context, client *kubernetes.Clientset, namespace, secretName string) (expiry time.Time, issuer string, ok bool) {
	sec, err := client.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		return time.Time{}, "", false
	}
	certData := sec.Data["tls.crt"]
	if len(certData) == 0 {
		return time.Time{}, "", false
	}
	block, _ := pem.Decode(certData)
	if block == nil {
		return time.Time{}, "", false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, "", false
	}
	iss := cert.Issuer.CommonName
	if iss == "" && len(cert.Issuer.Organization) > 0 {
		iss = strings.Join(cert.Issuer.Organization, " ")
	}
	if iss == "" {
		iss = "—"
	}
	return cert.NotAfter, iss, true
}
