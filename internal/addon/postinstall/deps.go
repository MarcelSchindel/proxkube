// Package postinstall contains the post-install hooks, Helm values generators,
// and annotation helpers for all addons. All dependencies on cmd-level state
// are injected via the Deps struct; the package itself has no import cycle with
// cmd/proxkube.
package postinstall

import (
	"context"
	"io"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/observability/health"
	"k8s.io/client-go/kubernetes"
)

// AddonRow is a re-export of addon.Row for callers of this package.
type AddonRow = addon.Row

// ExposureMode is a re-export of addon.ExposureMode for callers of this package.
type ExposureMode = addon.ExposureMode

// Deps holds every cmd-level function that postinstall logic needs but that
// cannot be imported directly (to avoid import cycles or because they wrap
// TUI/global state). Wire with buildPostInstallDeps() in cmd/proxkube.
type Deps struct {
	// German reports whether what the user sees in the cluster is in German.
	German func() bool

	// FetchAddonStatus returns the current install status of all addons.
	FetchAddonStatus func(cfg core.Config) ([]addon.Row, error)

	// AnyAddonUsesTailnet reports whether any addon is configured for tailnet exposure.
	AnyAddonUsesTailnet func(cfg core.Config) bool

	// DeployTraefikInternal creates the traefik-internal IngressClass + tailnet Service.
	DeployTraefikInternal func(cfg core.Config) error

	// ResolveAddonExposure returns the exposure mode (public/tailnet) for an addon.
	ResolveAddonExposure func(cfg core.Config, addonName string) addon.ExposureMode

	// FetchTraefikInternalHostname returns the cached MagicDNS hostname, or "".
	FetchTraefikInternalHostname func(cfg core.Config) string

	// StoreTraefikInternalHostname persists the MagicDNS hostname in a ConfigMap.
	StoreTraefikInternalHostname func(ctx context.Context, client *kubernetes.Clientset, hostname string) error

	// WaitForTailnetHostname polls until the Service has a MagicDNS hostname.
	WaitForTailnetHostname func(ctx context.Context, client *kubernetes.Clientset, ns, name string) (string, error)

	// AddonIngressClass returns the Traefik IngressClass name for an addon.
	AddonIngressClass func(cfg core.Config, addonName string) string

	// UKPatchCoreDNS patches the CoreDNS ConfigMap for hairpin DNS.
	UKPatchCoreDNS func(cfg core.Config, domain string) error

	// VMSSh runs a command on a remote VM via SSH and returns stdout.
	VMSSh func(cfg core.Config, ip, cmd string) (string, error)

	// PVESSH runs a command on the Proxmox host via SSH and returns its output.
	PVESSH func(cfg core.Config, cmd string) (string, error)

	// ExecInPod runs a command in a specific pod and returns stdout, stderr, error.
	ExecInPod func(cfg core.Config, ns, pod, container string, argv []string, stdin io.Reader) (string, string, error)

	// ExecInFirstPod runs a command in the first pod matching a label selector.
	ExecInFirstPod func(cfg core.Config, ns, selector string, argv []string, stdin io.Reader) (string, string, error)

	// AddonChecks returns all possible addon health checks for the given domain.
	AddonChecks func(cfg core.Config, domain string) []health.AddonCheck

	// SetupUptimeKuma creates the Uptime Kuma admin user and monitors.
	SetupUptimeKuma func(cfg core.Config, username, password string, monitors []UKMonitor) error
	// SyncUptimeKuma adds missing monitors (no user creation, no restart).
	SyncUptimeKuma func(cfg core.Config, username, password string, monitors []UKMonitor) error
	// RemoveUptimeKuma deletes monitors.
	RemoveUptimeKuma func(cfg core.Config, username, password string, monitors []UKMonitor) error
	// AppMonitors returns monitors for installed catalog/custom apps (proxkube app).
	AppMonitors func(cfg core.Config, domain string) []UKMonitor

	// ConfigureArgocdOIDC wires Authentik OIDC into ArgoCD. Lives in the gitops
	// package, but called from AuthentikPostInstall (here) when Authentik is
	// installed after ArgoCD. Wired via callback to avoid an import cycle.
	ConfigureArgocdOIDC func(cfg core.Config)

	// ConfigureGiteaOIDC registers Authentik as an OAuth2 source in Gitea.
	// Same callback pattern as ConfigureArgocdOIDC — lives in gitops package.
	ConfigureGiteaOIDC func(cfg core.Config)
}
