package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	certpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/cert"
)

// cert_status.go — `proxkube cert-status --json`: when the kubeadm
// control-plane certificates and the TLS certificates stored in the cluster
// expire. Used by proxkube Desktop for its expiry warnings.

type certStatusEntry struct {
	Kind     string `json:"kind"` // "kubeadm" or "tls"
	Name     string `json:"name"`
	Detail   string `json:"detail,omitempty"`
	Days     int    `json:"days"` // -1 = unknown
	NotAfter string `json:"notAfter,omitempty"`
	Error    string `json:"error,omitempty"`
}

func runCertStatus(cfg runtimeConfig) error {
	b, err := json.MarshalIndent(map[string]any{"certs": gatherCertStatus(cfg)}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func gatherCertStatus(cfg runtimeConfig) []certStatusEntry {
	var out []certStatusEntry
	snaps, _ := certpkg.GatherExpirySnapshot(cfg)
	for _, s := range snaps {
		e := certStatusEntry{Kind: "kubeadm", Name: "control-plane " + s.CP, Days: s.Days, Detail: "kubeadm certs check-expiration"}
		if s.HasErr {
			e.Error = s.Err
		}
		out = append(out, e)
	}
	if client, err := newKubernetesClient(cfg); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if list, err := client.CoreV1().Secrets("").List(ctx, metav1.ListOptions{FieldSelector: "type=kubernetes.io/tls"}); err == nil {
			out = append(out, tlsSecretExpiry(list.Items, time.Now())...)
		}
	}
	return out
}

// tlsSecretExpiry reads the leaf certificate of every TLS secret and returns
// its expiry, soonest first. Secrets without a parsable certificate are skipped.
func tlsSecretExpiry(secrets []corev1.Secret, now time.Time) []certStatusEntry {
	var out []certStatusEntry
	for _, s := range secrets {
		block, _ := pem.Decode(s.Data["tls.crt"])
		if block == nil {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		detail := c.Subject.CommonName
		if len(c.DNSNames) > 0 {
			detail = c.DNSNames[0]
		}
		out = append(out, certStatusEntry{
			Kind:     "tls",
			Name:     s.Namespace + "/" + s.Name,
			Detail:   detail,
			Days:     int(math.Floor(c.NotAfter.Sub(now).Hours() / 24)),
			NotAfter: c.NotAfter.UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Days < out[j].Days })
	return out
}
