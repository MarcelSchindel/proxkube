package gitops

// helm.go – reads what Helm has installed from its Secrets.

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// HelmReleaseInfo holds the decoded state of a Helm release secret.
type HelmReleaseInfo struct {
	// Stamp changes with everything Helm does to the release.
	Stamp   string
	Release string
	NS      string
	Chart   string
	Version string
	Config  map[string]any
}

// LoadLatestHelmReleaseInfo scans all namespaces for the latest Helm release secret
// and returns a map keyed by "release|namespace".
func LoadLatestHelmReleaseInfo(ctx context.Context, client kubernetes.Interface) (map[string]HelmReleaseInfo, error) {
	out := map[string]HelmReleaseInfo{}
	nsList, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return out, err
	}
	for _, ns := range nsList.Items {
		secrets, err := client.CoreV1().Secrets(ns.Name).List(ctx, metav1.ListOptions{LabelSelector: "owner=helm"})
		if err != nil {
			continue
		}
		type revEntry struct {
			sec corev1.Secret
			rev int
		}
		bestByRel := map[string]revEntry{}
		for _, s := range secrets.Items {
			rel := parseHelmReleaseNameFromSecret(s.Name)
			if rel == "" {
				continue
			}
			rev := parseHelmSecretRevision(s.Name)
			cur, ok := bestByRel[rel]
			if !ok || rev > cur.rev {
				bestByRel[rel] = revEntry{sec: s, rev: rev}
			}
		}
		for rel, item := range bestByRel {
			info, ok := decodeHelmReleaseInfo(item.sec)
			if !ok {
				continue
			}
			info.Release = rel
			info.NS = ns.Name
			info.Stamp = fmt.Sprintf("%d-%d", item.rev, item.sec.CreationTimestamp.Unix())
			out[rel+"|"+ns.Name] = info
		}
	}
	return out, nil
}

func parseHelmReleaseNameFromSecret(name string) string {
	// Helm 3 secrets are named: sh.helm.release.v1.<release>.v<N>
	const prefix = "sh.helm.release.v1."
	if !strings.HasPrefix(name, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(name, prefix)
	i := strings.LastIndex(rest, ".v")
	if i < 0 {
		return rest
	}
	return rest[:i]
}

func parseHelmSecretRevision(name string) int {
	parts := strings.Split(name, ".v")
	if len(parts) < 2 {
		return 0
	}
	rev, _ := strconv.Atoi(parts[len(parts)-1])
	return rev
}

func decodeHelmReleaseInfo(s corev1.Secret) (HelmReleaseInfo, bool) {
	raw := s.Data["release"]
	if len(raw) == 0 {
		return HelmReleaseInfo{}, false
	}
	decoded, err := base64.StdEncoding.DecodeString(string(raw))
	if err != nil {
		return HelmReleaseInfo{}, false
	}
	payload := decoded
	if len(decoded) >= 2 && decoded[0] == 0x1f && decoded[1] == 0x8b {
		gr, err := gzip.NewReader(bytes.NewReader(decoded))
		if err != nil {
			return HelmReleaseInfo{}, false
		}
		defer gr.Close()
		unzipped, err := io.ReadAll(gr)
		if err != nil {
			return HelmReleaseInfo{}, false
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
		Config map[string]any `json:"config"`
	}
	if err := json.Unmarshal(payload, &rel); err != nil {
		return HelmReleaseInfo{}, false
	}
	return HelmReleaseInfo{
		Chart:   strings.TrimSpace(rel.Chart.Metadata.Name),
		Version: strings.TrimSpace(rel.Chart.Metadata.Version),
		Config:  rel.Config,
	}, true
}
