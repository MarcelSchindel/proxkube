package gitops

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
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// HelmReleaseInfo holds the decoded state of a Helm release secret.
type HelmReleaseInfo struct {
	Release string
	NS      string
	Chart   string
	Version string
	Config  map[string]any
}

// InstalledAddonsNative detects installed addons by examining Helm release
// secrets and the set of existing namespaces.
func InstalledAddonsNative(ctx context.Context, client *kubernetes.Clientset, deps *Deps) ([]string, error) {
	helmRows := deps.CollectHelmRows(ctx, client)
	nsSet := deps.CollectNamespaces(ctx, client)
	out := make([]string, 0, len(deps.AddonNames))
	for _, a := range deps.AddonNames {
		if rel, ns, ok := deps.AddonHelmInfo(a); ok {
			if _, found := deps.FindHelmRelease(helmRows, rel, ns); found {
				out = append(out, a)
			} else if deps.ManifestFallback(a) && nsSet[ns] {
				out = append(out, a)
			}
			continue
		}
		ns := deps.AddonNamespace(a)
		if ns != "" && nsSet[ns] {
			out = append(out, a)
		}
	}
	return out, nil
}

// ApplyArgoRepoSecrets creates or replaces ArgoCD repository secrets for each repo.
func ApplyArgoRepoSecrets(ctx context.Context, repos []string, repoBase, user, token string, client *kubernetes.Clientset) error {
	for _, repo := range repos {
		name := "proxkube-gitea-repo-" + strings.TrimPrefix(repo, "addon-")
		_ = client.CoreV1().Secrets("argocd").Delete(ctx, name, metav1.DeleteOptions{})
		s := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: "argocd",
				Labels: map[string]string{
					"argocd.argoproj.io/secret-type": "repository",
					"proxkube.dev/argo-gitea-repo":   "true",
				},
			},
			StringData: map[string]string{
				"type":               "git",
				"url":                repoBase + "/" + repo,
				"username":           user,
				"password":           token,
				"project":            "default",
				"forceHttpBasicAuth": "true",
			},
		}
		if _, err := client.CoreV1().Secrets("argocd").Create(ctx, s, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create argocd repo secret %s: %w", name, err)
		}
	}
	return nil
}

// ApplyArgoApps creates or updates ArgoCD Application resources for each installed addon.
func ApplyArgoApps(ctx context.Context, cfg core.Config, client *kubernetes.Clientset, installed []string, repoBase string, deps *Deps) error {
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return err
	}
	dc, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		return err
	}
	gvr := schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	releaseMap, err := LoadLatestHelmReleaseInfo(ctx, client)
	if err != nil {
		return err
	}
	for _, addon := range installed {
		app, err := buildAddonArgoApp(addon, repoBase, releaseMap, deps)
		if err != nil {
			return err
		}
		existing, err := dc.Resource(gvr).Namespace("argocd").Get(ctx, app.GetName(), metav1.GetOptions{})
		if err == nil {
			app.SetResourceVersion(existing.GetResourceVersion())
			if _, err := dc.Resource(gvr).Namespace("argocd").Update(ctx, app, metav1.UpdateOptions{}); err != nil {
				return fmt.Errorf("update argocd app %s: %w", app.GetName(), err)
			}
			continue
		}
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get argocd app %s: %w", app.GetName(), err)
		}
		if _, err := dc.Resource(gvr).Namespace("argocd").Create(ctx, app, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create argocd app %s: %w", app.GetName(), err)
		}
	}
	return nil
}

// LoadLatestHelmReleaseInfo scans all namespaces for the latest Helm release secret
// and returns a map keyed by "release|namespace".
func LoadLatestHelmReleaseInfo(ctx context.Context, client *kubernetes.Clientset) (map[string]HelmReleaseInfo, error) {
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
