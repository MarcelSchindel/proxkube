package lifecycle

import (
	"testing"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
)

// ── AddonNameValid ────────────────────────────────────────────────────────────

func TestAddonNameValid(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"known addon metrics-server", "metrics-server", true},
		{"known addon longhorn", "longhorn", true},
		{"known addon monitoring", "monitoring", true},
		{"known addon tailscale", "tailscale", true},
		{"known addon argocd", "argocd", true},
		{"unknown addon", "not-an-addon", false},
		{"empty string", "", false},
		{"partial match", "metric", false},
		{"suffix match only", "server", false},
		{"uppercase does not match", "Longhorn", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := AddonNameValid(tc.in)
			if got != tc.want {
				t.Errorf("AddonNameValid(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

// ── AddonHelmInfo ─────────────────────────────────────────────────────────────

func TestAddonHelmInfo(t *testing.T) {
	tests := []struct {
		name        string
		in          string
		wantRelease string
		wantNS      string
		wantOK      bool
	}{
		{"metrics-server is helm", "metrics-server", "metrics-server", "kube-system", true},
		{"longhorn is helm", "longhorn", "longhorn", "longhorn-system", true},
		{"traefik is helm", "traefik", "traefik", "traefik", true},
		{"tailscale is helm", "tailscale", "tailscale-operator", "tailscale", true},
		{"argocd is helm", "argocd", "argocd", "argocd", true},
		// non-helm addons: hubble-ui, flux, renovate, vaultwarden, uptime-kuma
		{"hubble-ui is not helm", "hubble-ui", "", "", false},
		{"flux is not helm", "flux", "", "", false},
		{"renovate is not helm", "renovate", "", "", false},
		{"unknown addon", "not-an-addon", "", "", false},
		{"empty string", "", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotRelease, gotNS, gotOK := AddonHelmInfo(tc.in)
			if gotOK != tc.wantOK {
				t.Errorf("AddonHelmInfo(%q) ok=%v, want %v", tc.in, gotOK, tc.wantOK)
			}
			if tc.wantOK {
				if gotRelease != tc.wantRelease {
					t.Errorf("AddonHelmInfo(%q) release=%q, want %q", tc.in, gotRelease, tc.wantRelease)
				}
				if gotNS != tc.wantNS {
					t.Errorf("AddonHelmInfo(%q) ns=%q, want %q", tc.in, gotNS, tc.wantNS)
				}
			}
		})
	}
}

// ── ChartRefForAddon ──────────────────────────────────────────────────────────

func TestChartRefForAddon(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		wantEmpty bool
		wantChart string
	}{
		{"metrics-server has chart", "metrics-server", false, "metrics-server/metrics-server"},
		{"longhorn has chart", "longhorn", false, "longhorn/longhorn"},
		{"cert-manager has chart", "cert-manager", false, "jetstack/cert-manager"},
		{"woodpecker uses OCI", "woodpecker", false, "oci://ghcr.io/woodpecker-ci/helm/woodpecker"},
		// non-helm addons have no HelmChart field
		{"flux has no chart", "flux", true, ""},
		{"renovate has no chart", "renovate", true, ""},
		{"hubble-ui has no chart", "hubble-ui", true, ""},
		{"unknown addon returns empty", "not-an-addon", true, ""},
		{"empty string returns empty", "", true, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ChartRefForAddon(tc.in)
			if tc.wantEmpty && got != "" {
				t.Errorf("ChartRefForAddon(%q) = %q, want empty", tc.in, got)
			}
			if !tc.wantEmpty && got != tc.wantChart {
				t.Errorf("ChartRefForAddon(%q) = %q, want %q", tc.in, got, tc.wantChart)
			}
		})
	}
}

// ── NeedsDangerConfirm ────────────────────────────────────────────────────────

func TestNeedsDangerConfirm(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		// dangerous addons (DangerRemove: true in registry)
		{"longhorn is dangerous", "longhorn", true},
		{"gitea is dangerous", "gitea", true},
		{"authentik is dangerous", "authentik", true},
		{"vault is dangerous", "vault", true},
		{"monitoring is dangerous", "monitoring", true},
		{"harbor is dangerous", "harbor", true},
		// safe addons
		{"metrics-server is safe", "metrics-server", false},
		{"traefik is safe", "traefik", false},
		{"cert-manager is safe", "cert-manager", false},
		{"metallb is safe", "metallb", false},
		{"tailscale is safe", "tailscale", false},
		// unknown
		{"unknown addon is safe", "not-an-addon", false},
		{"empty string is safe", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NeedsDangerConfirm(tc.in)
			if got != tc.want {
				t.Errorf("NeedsDangerConfirm(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

// ── ShouldDeleteNamespaceOnRemove ─────────────────────────────────────────────

func TestShouldDeleteNamespaceOnRemove(t *testing.T) {
	tests := []struct {
		name  string
		addon string
		ns    string
		want  bool
	}{
		// addon with DeleteNSOnRemove:true
		{"metallb deletes ns", "metallb", "metallb-system", true},
		{"cert-manager deletes ns", "cert-manager", "cert-manager", true},
		{"longhorn deletes ns", "longhorn", "longhorn-system", true},
		{"traefik deletes ns", "traefik", "traefik", true},
		{"gitea deletes ns", "gitea", "gitea", true},
		// addon with DeleteNSOnRemove explicitly false in registry:
		// ShouldDeleteNamespaceOnRemove returns d.DeleteNSOnRemove (false), NOT the ns fallback.
		{"external-dns has DeleteNSOnRemove:false → false", "external-dns", "kube-system", false},
		{"external-dns empty ns also false", "external-dns", "", false},
		// unknown addon: ns non-empty → true, empty → false
		{"unknown non-empty ns → true", "not-an-addon", "some-ns", true},
		{"unknown empty ns → false", "not-an-addon", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ShouldDeleteNamespaceOnRemove(tc.addon, tc.ns)
			if got != tc.want {
				t.Errorf("ShouldDeleteNamespaceOnRemove(%q,%q) = %v, want %v", tc.addon, tc.ns, got, tc.want)
			}
		})
	}
}

// ── ResolveAddonRow ───────────────────────────────────────────────────────────

func TestResolveAddonRow(t *testing.T) {
	// A fake helm release for metrics-server in kube-system.
	helmRows := []HelmRow{
		{Release: "metrics-server", NS: "kube-system", Chart: "metrics-server-3.12.0", Version: "3.12.0"},
		{Release: "longhorn", NS: "longhorn-system", Chart: "longhorn-1.6.2", Version: "1.6.2"},
	}

	// namespace set with flux-system present (for manifest-based addon)
	nsSet := map[string]bool{
		"flux-system": true,
		"kube-system": true,
	}

	// service set for hubble-ui (service-based addon)
	svcSet := map[string]bool{
		"hubble-ui": true,
	}

	tests := []struct {
		name          string
		addon         string
		wantStatus    string
		wantChart     string
		wantNamespace string
	}{
		{
			"metrics-server installed via helm",
			"metrics-server",
			"installed", "metrics-server-3.12.0", "kube-system",
		},
		{
			"longhorn installed via helm",
			"longhorn",
			"installed", "longhorn-1.6.2", "longhorn-system",
		},
		{
			"cert-manager not installed (no helm row, no namespace)",
			"cert-manager",
			"not installed", "", "",
		},
		{
			"flux installed via namespace (manifest addon)",
			"flux",
			"installed", "(manifest)", "flux-system",
		},
		{
			"renovate not installed (namespace not present)",
			"renovate",
			"not installed", "", "",
		},
		{
			"hubble-ui installed via service",
			"hubble-ui",
			"installed", "(manifest)", "kube-system",
		},
		{
			// alertmanager has Namespace: "monitoring" but no helm/service info,
			// and monitoring namespace is NOT in nsSet → not installed
			"alertmanager not in nsSet → not installed",
			"alertmanager",
			"not installed", "", "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			row := ResolveAddonRow(tc.addon, helmRows, nsSet, svcSet)
			if row.Name != tc.addon {
				t.Errorf("row.Name = %q, want %q", row.Name, tc.addon)
			}
			if row.Status != tc.wantStatus {
				t.Errorf("ResolveAddonRow(%q).Status = %q, want %q", tc.addon, row.Status, tc.wantStatus)
			}
			if tc.wantChart != "" && row.Chart != tc.wantChart {
				t.Errorf("ResolveAddonRow(%q).Chart = %q, want %q", tc.addon, row.Chart, tc.wantChart)
			}
			if tc.wantNamespace != "" && row.Namespace != tc.wantNamespace {
				t.Errorf("ResolveAddonRow(%q).Namespace = %q, want %q", tc.addon, row.Namespace, tc.wantNamespace)
			}
		})
	}
}

// ── ResolveAddonRow — argocd manifest fallback ────────────────────────────────

func TestResolveAddonRow_ManifestFallback(t *testing.T) {
	// argocd has ManifestFallback:true — if no helm row but ns exists, treat as installed.
	nsSet := map[string]bool{"argocd": true}
	row := ResolveAddonRow("argocd", nil, nsSet, nil)
	if row.Status != "installed" {
		t.Errorf("argocd manifest fallback: Status = %q, want \"installed\"", row.Status)
	}
	if row.Chart != "(manifest)" {
		t.Errorf("argocd manifest fallback: Chart = %q, want \"(manifest)\"", row.Chart)
	}
}

// ── parseHelmReleaseNameFromSecret ────────────────────────────────────────────

func TestParseHelmReleaseNameFromSecret(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"normal secret", "sh.helm.release.v1.traefik.v3", "traefik"},
		{"multi-part release", "sh.helm.release.v1.kube-prometheus-stack.v12", "kube-prometheus-stack"},
		{"version v1", "sh.helm.release.v1.cert-manager.v1", "cert-manager"},
		{"wrong prefix", "helm.release.v1.traefik.v3", ""},
		// no .vN suffix at all: parseHelmReleaseNameFromSecret returns "" because
		// LastIndex(".v") is -1 for a string that has no ".v" after the prefix.
		// The function interprets no version suffix as missing/invalid.
		{"no version suffix", "sh.helm.release.v1.traefik", ""},
		{"empty", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseHelmReleaseNameFromSecret(tc.input)
			if got != tc.want {
				t.Errorf("parseHelmReleaseNameFromSecret(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

// ── parseOwnershipConflict ────────────────────────────────────────────────────

func TestParseOwnershipConflict(t *testing.T) {
	tests := []struct {
		name          string
		msg           string
		wantKind      string
		wantObjName   string
		wantNamespace string
	}{
		{
			"ServiceAccount conflict",
			`rendered manifests contain a resource that already exists. Unable to continue with install: ServiceAccount "operator" in namespace "tailscale" exists and cannot be imported`,
			"ServiceAccount", "operator", "tailscale",
		},
		{
			"ClusterRole conflict (empty namespace)",
			`ClusterRole "tailscale-operator" in namespace "" exists and cannot be imported`,
			"ClusterRole", "tailscale-operator", "",
		},
		{
			"CustomResourceDefinition conflict",
			`CustomResourceDefinition "connectors.tailscale.com" in namespace "" exists and cannot be imported`,
			"CustomResourceDefinition", "connectors.tailscale.com", "",
		},
		{
			"Deployment conflict",
			`Deployment "operator" in namespace "tailscale" exists and cannot be imported`,
			"Deployment", "operator", "tailscale",
		},
		{
			"no match",
			"some random error without ownership conflict pattern",
			"", "", "",
		},
		{"empty string", "", "", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotKind, gotName, gotNS := parseOwnershipConflict(tc.msg)
			if gotKind != tc.wantKind {
				t.Errorf("kind = %q, want %q", gotKind, tc.wantKind)
			}
			if gotName != tc.wantObjName {
				t.Errorf("name = %q, want %q", gotName, tc.wantObjName)
			}
			if gotNS != tc.wantNamespace {
				t.Errorf("namespace = %q, want %q", gotNS, tc.wantNamespace)
			}
		})
	}
}

// ── isClusterScopedConflictKind ───────────────────────────────────────────────

func TestIsClusterScopedConflictKind(t *testing.T) {
	tests := []struct {
		kind string
		want bool
	}{
		{"CustomResourceDefinition", true},
		{"ClusterRole", true},
		{"ClusterRoleBinding", true},
		{"IngressClass", true},
		{"ServiceAccount", false},
		{"Secret", false},
		{"Role", false},
		{"RoleBinding", false},
		{"Deployment", false},
		{"", false},
	}
	for _, tc := range tests {
		t.Run(tc.kind, func(t *testing.T) {
			got := isClusterScopedConflictKind(tc.kind)
			if got != tc.want {
				t.Errorf("isClusterScopedConflictKind(%q) = %v, want %v", tc.kind, got, tc.want)
			}
		})
	}
}

// ── splitAuthParams ───────────────────────────────────────────────────────────

func TestSplitAuthParams(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			"basic params",
			`realm="https://ghcr.io/token",service="ghcr.io",scope="repository:foo/bar:pull"`,
			[]string{`realm="https://ghcr.io/token"`, `service="ghcr.io"`, `scope="repository:foo/bar:pull"`},
		},
		{
			"comma inside quotes not split",
			`realm="https://example.com/a,b",service="svc"`,
			[]string{`realm="https://example.com/a,b"`, `service="svc"`},
		},
		{
			"single param",
			`realm="https://auth.example.com"`,
			[]string{`realm="https://auth.example.com"`},
		},
		{
			"empty string",
			"",
			nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := splitAuthParams(tc.input)
			if len(got) != len(tc.want) {
				t.Fatalf("splitAuthParams(%q) = %v (len %d), want len %d", tc.input, got, len(got), len(tc.want))
			}
			for i, v := range got {
				if v != tc.want[i] {
					t.Errorf("  [%d] got %q, want %q", i, v, tc.want[i])
				}
			}
		})
	}
}

// ── ClassifyAddonsForList ─────────────────────────────────────────────────────

// kube-system always exists; hubble-ui counts as installed only when its
// Service is there (regression: `addon list` reported it installed on every cluster).
func TestClassifyAddonsForListHubbleUI(t *testing.T) {
	nsSet := map[string]bool{"kube-system": true}
	status := func(svcSet map[string]bool) string {
		installed, _ := ClassifyAddonsForList(nil, nsSet, svcSet)
		for _, r := range installed {
			if r.Name == "hubble-ui" {
				return "installed"
			}
		}
		return "not installed"
	}
	if got := status(map[string]bool{}); got != "not installed" {
		t.Errorf("hubble-ui without service = %s, want not installed", got)
	}
	if got := status(map[string]bool{"hubble-ui": true}); got != "installed" {
		t.Errorf("hubble-ui with service = %s, want installed", got)
	}
}

func TestClassifyAddonsForList(t *testing.T) {
	helmRows := []HelmRow{
		{Release: "traefik", NS: "traefik", Chart: "traefik-29.0.0", Version: "29.0.0"},
	}
	nsSet := map[string]bool{"flux-system": true}

	installed, notInstalled := ClassifyAddonsForList(helmRows, nsSet, map[string]bool{})

	// traefik should be in installed
	foundTraefik := false
	for _, r := range installed {
		if r.Name == "traefik" && r.Status == "installed" {
			foundTraefik = true
		}
	}
	if !foundTraefik {
		t.Errorf("expected traefik in installed list, got installed=%v", installed)
	}

	// flux should be in installed (manifest, via ns)
	foundFlux := false
	for _, r := range installed {
		if r.Name == "flux" && r.Status == "installed" {
			foundFlux = true
		}
	}
	if !foundFlux {
		t.Errorf("expected flux in installed list (manifest fallback), got installed=%v", installed)
	}

	// metrics-server should be in not installed (no helm row)
	foundMetricsNotInstalled := false
	for _, r := range notInstalled {
		if r.Name == "metrics-server" && r.Status == "not installed" {
			foundMetricsNotInstalled = true
		}
	}
	if !foundMetricsNotInstalled {
		t.Errorf("expected metrics-server in not-installed list")
	}
}

// ── registry coverage sanity check ───────────────────────────────────────────

func TestAllRegistryAddonNames_AreValid(t *testing.T) {
	// Every name in addonpkg.Names must pass AddonNameValid.
	for _, name := range addonpkg.Names {
		if !AddonNameValid(name) {
			t.Errorf("AddonNameValid(%q) = false, expected true for registry entry", name)
		}
	}
}
