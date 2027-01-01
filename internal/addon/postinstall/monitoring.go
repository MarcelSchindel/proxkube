package postinstall

// monitoring.go — post-install hooks for observability addons:
// loki (+ Alloy), monitoring (kube-prometheus-stack), alertmanager.

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	lifecycle "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
	"github.com/MarcelSchindel/proxkube/internal/addon/values"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/grafana"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// ── loki ──────────────────────────────────────────────────────────────────────

// LokiPostInstall wires Loki as a Grafana datasource and installs Grafana Alloy.
func LokiPostInstall(cfg core.Config) error {
	// Grafana sidecar-compatible datasource ConfigMap — picked up automatically.
	ds := `apiVersion: v1
kind: ConfigMap
metadata:
  name: loki-grafana-datasource
  namespace: monitoring
  labels:
    grafana_datasource: "1"
data:
  loki-datasource.yaml: |
    apiVersion: 1
    datasources:
    - name: Loki
      type: loki
      url: http://loki.monitoring.svc.cluster.local:3100
      access: proxy
      isDefault: false
`
	if err := kubectlApply(cfg, ds); err != nil {
		fmt.Printf("  loki: warn: grafana datasource configmap: %v\n", err)
	}

	// Install Grafana Alloy as log shipper.
	fmt.Println("  loki: installing Grafana Alloy log shipper…")
	alloyValues := `alloy:
  configMap:
    content: |
      discovery.kubernetes "pods" {
        role = "pod"
      }

      discovery.relabel "pods" {
        targets = discovery.kubernetes.pods.targets
        rule {
          source_labels = ["__meta_kubernetes_pod_node_name"]
          target_label  = "__host__"
        }
        rule {
          source_labels = ["__meta_kubernetes_namespace"]
          target_label  = "namespace"
        }
        rule {
          source_labels = ["__meta_kubernetes_pod_name"]
          target_label  = "pod"
        }
        rule {
          source_labels = ["__meta_kubernetes_pod_container_name"]
          target_label  = "container"
        }
        rule {
          source_labels = ["__meta_kubernetes_pod_label_app_kubernetes_io_name"]
          target_label  = "app"
        }
      }

      loki.source.kubernetes "pods" {
        targets    = discovery.relabel.pods.output
        forward_to = [loki.write.default.receiver]
      }

      loki.write "default" {
        endpoint {
          url = "http://loki.monitoring.svc.cluster.local:3100/loki/api/v1/push"
        }
      }
`
	alloyVF, err := os.CreateTemp("", "proxkube-alloy-values-*.yaml")
	if err != nil {
		fmt.Printf("  loki: warn: alloy values tempfile: %v\n", err)
	} else {
		alloyPath := alloyVF.Name()
		defer os.Remove(alloyPath)
		if _, err := alloyVF.WriteString(alloyValues); err != nil {
			fmt.Printf("  loki: warn: alloy values write: %v\n", err)
		}
		alloyVF.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := lifecycle.RunHelmStream(ctx, []string{
			"upgrade", "--install", "alloy", "grafana/alloy",
			"-n", "monitoring", "--create-namespace",
			"--wait", "--timeout", "5m",
			"--values", alloyPath,
		}); err != nil {
			fmt.Printf("  loki: warn: alloy install: %v\n", err)
		}
	}
	return nil
}

// ── monitoring ────────────────────────────────────────────────────────────────

// MonitoringPostInstall runs post-install steps for kube-prometheus-stack:
// creates the Grafana Ingress, installs Loki, and configures Alertmanager.
func MonitoringPostInstall(deps *Deps, cfg core.Config) error {
	domain := clusterDomain(cfg)
	if domain != "" {
		fqdn := "grafana." + domain
		fmt.Printf("  monitoring: creating Ingress for Grafana at %s\n", fqdn)
		if err := manifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
			Name:             "grafana",
			Namespace:        "monitoring",
			FQDN:             fqdn,
			ServiceName:      "kube-prometheus-stack-grafana",
			ServicePort:      80,
			IngressClassName: deps.AddonIngressClass(cfg, "monitoring"),
			IssuerAnnotation: issuerAnnotation(cfg),
			EDNSAnnotation:   externalDNSAnnotationFor(deps, cfg, fqdn, "monitoring"),
			TLSSection:       tlsSection(cfg, fqdn),
		}); err != nil {
			return err
		}
	}

	applyDashboard(deps, cfg)

	if MonitoringSmall(cfg) {
		fmt.Println("  monitoring: profile 'small' — skipping Loki and Alertmanager")
	} else {
		installLokiAndAlerts(deps, cfg)
	}

	grafanaConfigureOIDC(deps, cfg)
	return nil
}

// applyDashboard gives Grafana the page of proxkube and lets Prometheus read
// what it shows. Without it monitoring still works, so problems only warn.
func applyDashboard(deps *Deps, cfg core.Config) {
	fmt.Println("  monitoring: adding the proxkube dashboard")
	board, err := grafana.Dashboard(deps.German != nil && deps.German())
	if err != nil {
		fmt.Printf("  monitoring: warn: dashboard: %v\n", err)
		return
	}
	cm, err := yaml.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "proxkube-dashboard", "namespace": "monitoring", "labels": map[string]string{"grafana_dashboard": "1"}},
		"data":     map[string]string{grafana.File: board},
	})
	if err != nil {
		fmt.Printf("  monitoring: warn: dashboard: %v\n", err)
		return
	}
	if err := kubectlApply(cfg, string(cm)); err != nil {
		fmt.Printf("  monitoring: warn: dashboard: %v\n", err)
	}
	if err := kubectlApply(cfg, grafana.Monitors); err != nil {
		fmt.Printf("  monitoring: warn: metrics of Traefik, Longhorn and cert-manager: %v\n", err)
	}
	// Traefik only lets in what its rules name, and it was there before Prometheus
	if !isAddonInstalled(deps, cfg, "traefik") || !envBool(cfg, "NETWORK_POLICIES_ENABLED", true) {
		return
	}
	rule, err := manifest.Render(manifest.AllowPrometheusScrape, nil)
	if err == nil {
		err = kubectlApply(cfg, strings.Replace(rule, "metadata:\n", "metadata:\n  namespace: traefik\n", 1))
	}
	if err != nil {
		fmt.Printf("  monitoring: warn: rule for the metrics of Traefik: %v\n", err)
	}
}

// MonitoringSmall reports whether MONITORING_PROFILE=small is set: Prometheus
// and Grafana only, short retention and memory limits — fits small clusters.
func MonitoringSmall(cfg core.Config) bool {
	return strings.EqualFold(strings.TrimSpace(envString(cfg, "MONITORING_PROFILE")), "small")
}

// installLokiAndAlerts installs Loki (bundled with the full monitoring
// profile) and configures Alertmanager routing.
func installLokiAndAlerts(deps *Deps, cfg core.Config) {
	// Install Loki (bundled with monitoring).
	fmt.Println("  monitoring: installing Loki…")
	lokiValues := AddonHelmValuesYAML(deps, cfg, "loki")
	lokiArgs := []string{
		"upgrade", "--install", "loki", "grafana/loki",
		"-n", "monitoring", "--create-namespace",
		"--wait", "--timeout", "10m",
	}
	if lokiValues != "" {
		vf, err := os.CreateTemp("", "proxkube-loki-values-*.yaml")
		if err != nil {
			fmt.Printf("  monitoring: warn: loki values tempfile: %v\n", err)
		} else {
			lokiPath := vf.Name()
			defer os.Remove(lokiPath)
			if _, err := vf.WriteString(lokiValues); err != nil {
				fmt.Printf("  monitoring: warn: loki values write: %v\n", err)
			}
			vf.Close()
			lokiArgs = append(lokiArgs, "--values", lokiPath)
		}
	}
	if f, err := values.OverrideFile("loki"); err != nil {
		fmt.Printf("  monitoring: warn: %v\n", err)
	} else if f != "" {
		fmt.Printf("  monitoring: own Loki values: %s\n", f)
		lokiArgs = append(lokiArgs, "--values", f)
	}
	lokiCtx, lokiCancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer lokiCancel()
	// Loki comes from the grafana repo, not the one of kube-prometheus-stack – add it first
	if err := lifecycle.EnsureHelmRepo(lokiCtx, "grafana/loki"); err != nil {
		fmt.Printf("  monitoring: warn: grafana helm repo: %v\n", err)
	}
	if err := lifecycle.RunHelmStream(lokiCtx, lokiArgs); err != nil {
		fmt.Printf("  monitoring: warn: loki install: %v\n", err)
	} else {
		if err := LokiPostInstall(cfg); err != nil {
			fmt.Printf("  monitoring: warn: loki post-install: %v\n", err)
		}
	}

	// Configure Alertmanager routing.
	if err := AlertmanagerPostInstall(cfg); err != nil {
		fmt.Printf("  monitoring: warn: alertmanager config: %v\n", err)
	}
}

// ── grafana OIDC ─────────────────────────────────────────────────────────────

// MonitoringEnsureGrafanaOIDCPlaceholderSecret creates a placeholder
// `grafana-oidc-credentials` Secret in the monitoring namespace IF none exists.
// PreInstall hook to avoid a `helm install --wait` deadlock — the Grafana
// pod will not start without the envFromSecret target Secret existing.
// grafanaConfigureOIDC overwrites the placeholder with the real Authentik
// credentials in PostInstall.
func MonitoringEnsureGrafanaOIDCPlaceholderSecret(cfg core.Config) error {
	if !envBool(cfg, "ADDON_AUTHENTIK", false) {
		return nil
	}
	ensureNamespace(cfg, "monitoring")
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.CoreV1().Secrets("monitoring").Get(ctx, "grafana-oidc-credentials", metav1.GetOptions{}); err == nil {
		return nil
	}
	return createOrUpdateSecret(cfg, "monitoring", "grafana-oidc-credentials", map[string]string{
		"GF_AUTH_GENERIC_OAUTH_CLIENT_ID":     "placeholder",
		"GF_AUTH_GENERIC_OAUTH_CLIENT_SECRET": "placeholder",
	})
}

// grafanaConfigureOIDC creates an Authentik OIDC application for Grafana and
// writes ONLY the credentials to the Secret `grafana-oidc-credentials`. The
// non-secret OIDC config (URLs, scopes, role mapping, server URL) lives in
// the helm values produced by monitoringValuesYAML — committable to GitOps.
//
// GitOps-safe: ArgoCD reconciles the chart-managed Deployment to the helm
// values which only reference the Secret name; the credential Secret is
// not in the GitOps repo.
func grafanaConfigureOIDC(deps *Deps, cfg core.Config) {
	if !envBool(cfg, "ADDON_AUTHENTIK", false) {
		return
	}
	domain := clusterDomain(cfg)
	if domain == "" {
		return
	}
	if _, _, err := deps.ExecInFirstPod(cfg, "authentik",
		"app.kubernetes.io/component=worker", []string{"echo", "ok"}, nil); err != nil {
		fmt.Println("  monitoring: Authentik not reachable, skipping Grafana OIDC setup")
		return
	}

	fmt.Println("  monitoring: configuring Grafana OIDC auth via Authentik…")
	grafanaFQDN := "grafana." + domain
	redirectURIs := []string{"https://" + grafanaFQDN + "/login/generic_oauth"}

	clientID, clientSecret, err := AuthentikCreateOIDCApp(cfg, "grafana", redirectURIs)
	if err != nil {
		fmt.Printf("  monitoring: warn: Grafana Authentik OIDC app: %v\n", err)
		return
	}
	fmt.Printf("  monitoring: Authentik app created (client_id=%s)\n", clientID)

	if err := createOrUpdateSecret(cfg, "monitoring", "grafana-oidc-credentials", map[string]string{
		// Key names match the Grafana env var names exactly — the chart's
		// envFromSecret directive turns each Secret key into an env var.
		"GF_AUTH_GENERIC_OAUTH_CLIENT_ID":     clientID,
		"GF_AUTH_GENERIC_OAUTH_CLIENT_SECRET": clientSecret,
	}); err != nil {
		fmt.Printf("  monitoring: warn: write Secret: %v\n", err)
		return
	}

	if _, err := kubectlRun(cfg, "rollout", "restart",
		"deployment/kube-prometheus-stack-grafana", "-n", "monitoring"); err != nil {
		fmt.Printf("  monitoring: warn: rollout restart: %v\n", err)
	}
	fmt.Println("  monitoring: ✓ Grafana OIDC configured — k8s-admins → Admin, others → Viewer")
	fmt.Printf("  monitoring: open https://%s/login → Sign in with Authentik\n", grafanaFQDN)
}

// ── alertmanager ─────────────────────────────────────────────────────────────

// AlertmanagerPostInstall configures Alertmanager with Discord or Slack webhooks
// and sends a test notification.
func AlertmanagerPostInstall(cfg core.Config) error {
	var globalBlock, receiversBlock string

	discordURL := strings.TrimSpace(envString(cfg, "ALERTMANAGER_DISCORD_WEBHOOK"))
	slackURL := strings.TrimSpace(envString(cfg, "ALERTMANAGER_SLACK_WEBHOOK"))
	slackChannel := strings.TrimSpace(envString(cfg, "ALERTMANAGER_SLACK_CHANNEL"))

	switch {
	case discordURL != "":
		globalBlock = "    global:\n      resolve_timeout: 5m\n"
		// discord_configs (Alertmanager ≥0.27) sends the native Discord embed format.
		// webhook_configs sends Alertmanager's own JSON envelope which Discord rejects silently.
		receiversBlock = fmt.Sprintf(
			"      discord_configs:\n      - webhook_url: '%s'\n        send_resolved: true\n", discordURL)
	case slackURL != "":
		if slackChannel == "" {
			slackChannel = "#alerts"
		}
		globalBlock = fmt.Sprintf("    global:\n      slack_api_url: '%s'\n", slackURL)
		receiversBlock = fmt.Sprintf(
			"      slack_configs:\n      - channel: '%s'\n        send_resolved: true\n", slackChannel)
	}

	fmt.Println("  alertmanager: applying config secret")
	if err := manifestApply(cfg, manifest.AlertmanagerSecret, manifest.AlertmanagerVars{
		GlobalBlock:    globalBlock,
		ReceiversBlock: receiversBlock,
	}); err != nil {
		return fmt.Errorf("alertmanager: secret: %w", err)
	}

	if _, err := kubectlRun(cfg, "rollout", "restart",
		"statefulset/alertmanager-kube-prometheus-stack-alertmanager",
		"-n", "monitoring"); err != nil {
		fmt.Printf("  alertmanager: warn: rollout restart: %v\n", err)
	}

	// Send a test notification so the user knows the webhook is wired up.
	switch {
	case discordURL != "":
		fmt.Println("  alertmanager: sending Discord test notification…")
		payload := `{"content":"✅ **Alertmanager** is configured and connected to this channel."}`
		resp, err := http.Post(discordURL, "application/json", bytes.NewBufferString(payload))
		if err != nil {
			fmt.Printf("  alertmanager: warn: discord test notification: %v\n", err)
		} else {
			resp.Body.Close()
			fmt.Println("  alertmanager: ✓ Discord test notification sent")
		}
	case slackURL != "":
		fmt.Println("  alertmanager: sending Slack test notification…")
		payload := `{"text":"✅ *Alertmanager* is configured and connected to this channel."}`
		resp, err := http.Post(slackURL, "application/json", bytes.NewBufferString(payload))
		if err != nil {
			fmt.Printf("  alertmanager: warn: slack test notification: %v\n", err)
		} else {
			resp.Body.Close()
			fmt.Println("  alertmanager: ✓ Slack test notification sent")
		}
	}
	return nil
}
