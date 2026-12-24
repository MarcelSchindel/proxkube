package main

// uptime_kuma.go — thin shim that delegates post-install logic for Uptime Kuma
// to internal/addon/uptimekuma.  Only the cmd-level orchestrator
// (runUptimeKumaInstall) and the accepted-codes helper (addonAcceptedCodes)
// remain here; all implementation lives in the internal package.

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/addon/uptimekuma"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
)

// buildUptimeKumaDeps constructs an uptimekuma.Deps from main-package helpers.
func buildUptimeKumaDeps() uptimekuma.Deps {
	return uptimekuma.Deps{
		KubectlRun:         kubectlRun,
		ExecInFirstPod:     execInFirstPod,
		NewK8sClient:       newKubernetesClient,
		AddonAcceptedCodes: addonAcceptedCodes,
	}
}

// ukPatchCoreDNS delegates to uptimekuma.PatchCoreDNS.
func ukPatchCoreDNS(cfg runtimeConfig, domain string) error {
	return uptimekuma.PatchCoreDNS(buildUptimeKumaDeps(), cfg, domain)
}

// runUptimeKumaInstall is the cmd-level orchestrator for the uptime-kuma addon.
func runUptimeKumaInstall(cfg runtimeConfig) error {
	if err := blockIfGitopsEnforced(cfg, "install", "uptime-kuma"); err != nil {
		return err
	}
	fmt.Println("Installing addon: uptime-kuma")

	version := strings.TrimSpace(envString(cfg, "UPTIME_KUMA_VERSION"))
	if version == "" {
		version = uptimeKumaDefaultVersion(cfg)
	}
	storage := strings.TrimSpace(envString(cfg, "UPTIME_KUMA_STORAGE"))
	if storage == "" {
		storage = "1Gi"
	}
	sc := storageClassForAddon(cfg, "UPTIME_KUMA_STORAGE_CLASS")
	scLine := ""
	if sc != "" {
		scLine = "  storageClassName: " + sc + "\n"
	}

	if err := manifestApply(cfg, manifest.UptimeKumaStack, manifest.UptimeKumaVars{
		Version:          version,
		Storage:          storage,
		StorageClassLine: scLine,
	}); err != nil {
		return fmt.Errorf("uptime-kuma: apply stack: %w", err)
	}
	fmt.Println("  uptime-kuma: namespace, PVC, deployment and service applied")

	domain := clusterDomain(cfg)
	if domain != "" {
		fqdn := "status." + domain
		fmt.Printf("  uptime-kuma: creating Ingress for %s\n", fqdn)
		if err := manifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
			Name:             "uptime-kuma",
			Namespace:        "uptime-kuma",
			FQDN:             fqdn,
			ServiceName:      "uptime-kuma",
			ServicePort:      3001,
			IngressClassName: addonIngressClass(cfg, "uptime-kuma"),
			IssuerAnnotation: issuerAnnotation(cfg),
			EDNSAnnotation:   externalDNSAnnotationFor(cfg, fqdn, "uptime-kuma"),
			TLSSection:       tlsSection(cfg, fqdn),
		}); err != nil {
			return fmt.Errorf("uptime-kuma: ingress: %w", err)
		}
	}
	printAddonURL(cfg, "uptime-kuma")
	return uptimeKumaPostInstall(cfg)
}

// addonAcceptedCodes returns accepted HTTP status codes for a given addon URL type.
func addonAcceptedCodes(addon, urlType string) string {
	d := addonByName(addon)
	if d == nil {
		return "200-299"
	}
	if urlType == "ext" && d.AcceptedExt != "" {
		return d.AcceptedExt
	}
	if urlType == "int" && d.AcceptedInt != "" {
		return d.AcceptedInt
	}
	// Fall back to ext codes for int if only ext is set (e.g. longhorn, hubble-ui).
	if d.AcceptedExt != "" {
		return d.AcceptedExt
	}
	return "200-299"
}

// uptimeKumaDefaultVersion picks the image tag when UPTIME_KUMA_VERSION is
// unset: "2-slim" (no bundled Chromium/MariaDB — ~180 MB instead of ~600 MB
// and far fewer CVEs) unless an existing install uses the embedded MariaDB,
// which only the full "2" image contains. When an existing install cannot be
// inspected (pod down), its current tag is kept.
func uptimeKumaDefaultVersion(cfg runtimeConfig) string {
	image, _ := kubectlRun(cfg, "get", "deploy", "uptime-kuma", "-n", "uptime-kuma", "-o", "jsonpath={.spec.template.spec.containers[0].image}")
	out, err := kubectlRun(cfg, "exec", "-n", "uptime-kuma", "deploy/uptime-kuma", "--", "cat", "/app/data/db-config.json")
	return uptimeKumaTagForDB(out, err == nil, strings.TrimSpace(image))
}

func uptimeKumaTagForDB(dbConfig string, readable bool, currentImage string) string {
	if readable && strings.Contains(strings.ToLower(dbConfig), "embedded-mariadb") {
		return "2"
	}
	if !readable && strings.HasPrefix(currentImage, "louislam/uptime-kuma:") {
		return strings.TrimPrefix(currentImage, "louislam/uptime-kuma:")
	}
	return "2-slim"
}
