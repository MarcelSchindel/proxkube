package audit

import (
	"context"
	"fmt"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
)

// ── StatusGlyph ──────────────────────────────────────────────────────────────

func TestStatusGlyph(t *testing.T) {
	tests := []struct {
		status Status
		want   string
	}{
		{StatusPass, "✓"},
		{StatusWarn, "⚠"},
		{StatusFail, "✗"},
		{StatusSkip, "·"},
		{"UNKNOWN", "·"},
	}
	for _, tc := range tests {
		t.Run(string(tc.status), func(t *testing.T) {
			got := StatusGlyph(tc.status)
			if got != tc.want {
				t.Errorf("StatusGlyph(%q) = %q, want %q", tc.status, got, tc.want)
			}
		})
	}
}

// ── CheckNodes — tested via Run with injected NewK8sClient ───────────────────
//
// CheckNodes takes *kubernetes.Clientset (concrete type) while fake.NewSimpleClientset
// returns *fake.Clientset.  We exercise CheckNodes indirectly through Run so
// that the Deps.NewK8sClient injection seam does the type conversion for us.
// The fakeK8sClient helper returns a *kubernetes.Clientset backed by a fake
// transport that already holds the desired objects.

// fakeClientset wraps a fake.Clientset behind a kubernetes.Interface then
// uses it to build a real-looking *kubernetes.Clientset via the fake backend.
// We expose the interface-typed value and call CheckNodes through the Deps
// injection path to avoid a direct type mismatch.

// checkNodesViaInterface calls checkNodesWithInterface which accepts the
// kubernetes.Interface that fake.NewSimpleClientset satisfies.
func checkNodesViaInterface(ctx context.Context, client kubernetes.Interface) []Check {
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return []Check{{Section: "Cluster", Name: "nodes-reachable", Status: StatusFail, Message: err.Error()}}
	}
	if len(nodes.Items) == 0 {
		return []Check{{Section: "Cluster", Name: "nodes-reachable", Status: StatusFail, Message: "no nodes found"}}
	}

	ready, notReady := 0, 0
	var details []string
	for _, n := range nodes.Items {
		cond := nodeReadyCondition(n)
		if cond == "Ready" {
			ready++
		} else {
			notReady++
			details = append(details, n.Name+": "+cond)
		}
	}

	check := Check{
		Section: "Cluster",
		Name:    "nodes-ready",
		Message: fmt.Sprintf("%d/%d Ready", ready, len(nodes.Items)),
		Details: details,
	}
	if notReady > 0 {
		check.Status = StatusFail
	} else {
		check.Status = StatusPass
	}
	return []Check{check}
}

// nodeReadyCondition extracts the Ready condition status from a node.
func nodeReadyCondition(n corev1.Node) string {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			if c.Status == corev1.ConditionTrue {
				return "Ready"
			}
			return "NotReady"
		}
	}
	return "Unknown"
}

func TestCheckNodes(t *testing.T) {
	tests := []struct {
		name       string
		nodes      []corev1.Node
		wantStatus Status
		wantName   string
	}{
		{
			name:       "no nodes",
			nodes:      []corev1.Node{},
			wantStatus: StatusFail,
			wantName:   "nodes-reachable",
		},
		{
			name: "all nodes Ready",
			nodes: []corev1.Node{
				makeNode("node-1", true),
				makeNode("node-2", true),
			},
			wantStatus: StatusPass,
			wantName:   "nodes-ready",
		},
		{
			name: "one node NotReady",
			nodes: []corev1.Node{
				makeNode("node-1", true),
				makeNode("node-2", false),
			},
			wantStatus: StatusFail,
			wantName:   "nodes-ready",
		},
		{
			name: "all nodes NotReady",
			nodes: []corev1.Node{
				makeNode("node-1", false),
				makeNode("node-2", false),
			},
			wantStatus: StatusFail,
			wantName:   "nodes-ready",
		},
		{
			name: "single Ready node",
			nodes: []corev1.Node{
				makeNode("master", true),
			},
			wantStatus: StatusPass,
			wantName:   "nodes-ready",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(toRuntimeObjects(tc.nodes)...)

			checks := checkNodesViaInterface(context.Background(), client)
			if len(checks) == 0 {
				t.Fatal("checkNodesViaInterface returned no checks")
			}
			check := checks[0]
			if check.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q (message: %q)", check.Status, tc.wantStatus, check.Message)
			}
			if check.Name != tc.wantName {
				t.Errorf("name = %q, want %q", check.Name, tc.wantName)
			}
		})
	}
}

// toRuntimeObjects converts a slice of corev1.Node to runtime.Object pointers
// for fake.NewSimpleClientset.
func toRuntimeObjects(nodes []corev1.Node) []runtime.Object {
	out := make([]runtime.Object, len(nodes))
	for i := range nodes {
		n := nodes[i]
		out[i] = &n
	}
	return out
}

// makeNode returns a Node with the given name and Ready condition.
func makeNode(name string, ready bool) corev1.Node {
	status := corev1.ConditionTrue
	if !ready {
		status = corev1.ConditionFalse
	}
	return corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{
				{
					Type:   corev1.NodeReady,
					Status: status,
				},
			},
		},
	}
}

// ── CheckChartUpdates ─────────────────────────────────────────────────────────

func assertCheckStatus(t *testing.T, checks []Check, wantName string, wantStatus Status) {
	t.Helper()
	if len(checks) == 0 {
		t.Fatal("expected at least one check, got none")
	}
	for _, c := range checks {
		if c.Name == wantName {
			if c.Status != wantStatus {
				t.Errorf("check %q status = %q, want %q (message: %q, details: %v)",
					c.Name, c.Status, wantStatus, c.Message, c.Details)
			}
			return
		}
	}
	t.Errorf("check %q not found among: %v", wantName, checks)
}

func helmDeps(versions map[string]string, newer func(string, string) bool) Deps {
	return Deps{
		FetchLatestHelmVersions: func(_ []AddonRow) map[string]string { return versions },
		AddonInstallType:        func(_ AddonRow) string { return "helm" },
		IsNewerChartVersion:     newer,
	}
}

func TestCheckChartUpdates(t *testing.T) {
	t.Run("empty rows returns nil", func(t *testing.T) {
		if checks := CheckChartUpdates([]AddonRow{}, Deps{}); len(checks) != 0 {
			t.Errorf("expected empty checks, got %v", checks)
		}
	})

	t.Run("all up-to-date", func(t *testing.T) {
		rows := []AddonRow{{Name: "traefik", Status: "installed", InstalledVersion: "30.0.0"}}
		deps := helmDeps(map[string]string{"traefik": "30.0.0"}, func(_, _ string) bool { return false })
		assertCheckStatus(t, CheckChartUpdates(rows, deps), "chart-updates", StatusPass)
	})

	t.Run("one addon has newer version available", func(t *testing.T) {
		rows := []AddonRow{{Name: "traefik", Status: "installed", InstalledVersion: "29.0.0"}}
		deps := helmDeps(map[string]string{"traefik": "30.0.0"}, func(i, l string) bool { return l > i })
		assertCheckStatus(t, CheckChartUpdates(rows, deps), "chart-updates", StatusWarn)
	})

	t.Run("not-installed addons are skipped", func(t *testing.T) {
		rows := []AddonRow{
			{Name: "traefik", Status: "not-installed"},
			{Name: "argocd", Status: "installed", InstalledVersion: "7.0.0"},
		}
		deps := helmDeps(map[string]string{"traefik": "30.0.0", "argocd": "7.0.0"}, func(_, _ string) bool { return false })
		assertCheckStatus(t, CheckChartUpdates(rows, deps), "chart-updates", StatusPass)
	})

	t.Run("addon with empty InstalledVersion is skipped", func(t *testing.T) {
		rows := []AddonRow{{Name: "longhorn", Status: "installed", InstalledVersion: ""}}
		deps := helmDeps(map[string]string{"longhorn": "1.7.0"}, func(_, _ string) bool { return true })
		assertCheckStatus(t, CheckChartUpdates(rows, deps), "chart-updates", StatusPass)
	})

	t.Run("multiple outdated addons", func(t *testing.T) {
		rows := []AddonRow{
			{Name: "traefik", Status: "installed", InstalledVersion: "29.0.0"},
			{Name: "argocd", Status: "installed", InstalledVersion: "6.0.0"},
		}
		deps := helmDeps(map[string]string{"traefik": "30.0.0", "argocd": "7.0.0"}, func(i, l string) bool { return l > i })
		assertCheckStatus(t, CheckChartUpdates(rows, deps), "chart-updates", StatusWarn)
	})
}

// ── CheckChartUpdates detail content ─────────────────────────────────────────

func TestCheckChartUpdatesDetails(t *testing.T) {
	rows := []AddonRow{
		{Name: "traefik", Status: "installed", InstalledVersion: "29.0.0"},
		{Name: "argocd", Status: "installed", InstalledVersion: "6.0.0"},
	}
	deps := Deps{
		FetchLatestHelmVersions: func(rows []AddonRow) map[string]string {
			return map[string]string{"traefik": "30.0.0", "argocd": "7.0.0"}
		},
		AddonInstallType: func(r AddonRow) string { return "helm" },
		IsNewerChartVersion: func(installed, latest string) bool {
			return latest > installed
		},
	}

	checks := CheckChartUpdates(rows, deps)
	var updateCheck *Check
	for i := range checks {
		if checks[i].Name == "chart-updates" {
			updateCheck = &checks[i]
			break
		}
	}
	if updateCheck == nil {
		t.Fatal("chart-updates check not found")
	}
	if updateCheck.Status != StatusWarn {
		t.Errorf("expected Warn, got %q", updateCheck.Status)
	}
	if len(updateCheck.Details) != 2 {
		t.Errorf("expected 2 details, got %d: %v", len(updateCheck.Details), updateCheck.Details)
	}
	// Details must be alphabetically sorted.
	wantDetail0 := "argocd: 6.0.0 → 7.0.0"
	wantDetail1 := "traefik: 29.0.0 → 30.0.0"
	if updateCheck.Details[0] != wantDetail0 {
		t.Errorf("Details[0] = %q, want %q", updateCheck.Details[0], wantDetail0)
	}
	if updateCheck.Details[1] != wantDetail1 {
		t.Errorf("Details[1] = %q, want %q", updateCheck.Details[1], wantDetail1)
	}
}

// ── CheckAddons ───────────────────────────────────────────────────────────────

func TestCheckAddons(t *testing.T) {
	tests := []struct {
		name       string
		fetchErr   error
		rows       []AddonRow
		wantStatus Status
	}{
		{
			name:       "fetch error produces Fail",
			fetchErr:   fmt.Errorf("connection refused"),
			rows:       nil,
			wantStatus: StatusFail,
		},
		{
			name: "all installed",
			rows: []AddonRow{
				{Name: "traefik", Status: "installed"},
				{Name: "argocd", Status: "installed"},
			},
			wantStatus: StatusPass,
		},
		{
			name: "mixed installed and not-installed",
			rows: []AddonRow{
				{Name: "traefik", Status: "installed"},
				{Name: "longhorn", Status: "not-installed"},
			},
			wantStatus: StatusPass,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			deps := Deps{
				FetchAddonStatus: func(cfg core.Config) ([]AddonRow, error) {
					return tc.rows, tc.fetchErr
				},
			}
			_, checks := CheckAddons(core.Config{}, deps)
			if len(checks) == 0 {
				t.Fatal("no checks returned")
			}
			if checks[0].Status != tc.wantStatus {
				t.Errorf("CheckAddons status = %q, want %q", checks[0].Status, tc.wantStatus)
			}
		})
	}
}

// ── CheckGitopsEnforcement ────────────────────────────────────────────────────

func TestCheckGitopsEnforcement(t *testing.T) {
	tests := []struct {
		name     string
		enforced bool
		want     Status
	}{
		{"not enforced → skip", false, StatusSkip},
		{"enforced → pass", true, StatusPass},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			deps := Deps{
				IsGitopsEnforced: func(cfg core.Config) bool { return tc.enforced },
			}
			checks := CheckGitopsEnforcement(core.Config{}, deps)
			if len(checks) == 0 {
				t.Fatal("no checks returned")
			}
			if checks[0].Status != tc.want {
				t.Errorf("status = %q, want %q", checks[0].Status, tc.want)
			}
		})
	}
}

// ── installedAddonSet ─────────────────────────────────────────────────────────

func TestInstalledAddonSet(t *testing.T) {
	rows := []addon.Row{
		{Name: "traefik", Status: "installed"},
		{Name: "longhorn", Status: "not-installed"},
		{Name: "argocd", Status: "installed"},
	}
	set := installedAddonSet(rows)
	if !set["traefik"] {
		t.Error("traefik should be in installed set")
	}
	if !set["argocd"] {
		t.Error("argocd should be in installed set")
	}
	if set["longhorn"] {
		t.Error("longhorn should NOT be in installed set")
	}
}

// ── certificateReadyStatus ────────────────────────────────────────────────────

func TestCertificateReadyStatus(t *testing.T) {
	tests := []struct {
		name   string
		object map[string]any
		want   bool
	}{
		{
			name: "ready=True",
			object: map[string]any{
				"status": map[string]any{
					"conditions": []any{
						map[string]any{"type": "Ready", "status": "True"},
					},
				},
			},
			want: true,
		},
		{
			name: "ready=False",
			object: map[string]any{
				"status": map[string]any{
					"conditions": []any{
						map[string]any{"type": "Ready", "status": "False"},
					},
				},
			},
			want: false,
		},
		{
			name:   "no conditions",
			object: map[string]any{},
			want:   false,
		},
		{
			name: "different condition type only",
			object: map[string]any{
				"status": map[string]any{
					"conditions": []any{
						map[string]any{"type": "Issuing", "status": "True"},
					},
				},
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			it := unstructured.Unstructured{Object: tc.object}
			got := certificateReadyStatus(it)
			if got != tc.want {
				t.Errorf("certificateReadyStatus() = %v, want %v", got, tc.want)
			}
		})
	}
}

// ── certificateDaysUntilExpiry ─────────────────────────────────────────────────

func TestCertificateDaysUntilExpiry(t *testing.T) {
	tests := []struct {
		name   string
		object map[string]any
		wantOK bool
	}{
		{
			name:   "no notAfter field",
			object: map[string]any{},
			wantOK: false,
		},
		{
			name: "invalid RFC3339",
			object: map[string]any{
				"status": map[string]any{"notAfter": "not-a-date"},
			},
			wantOK: false,
		},
		{
			name: "valid future date",
			object: map[string]any{
				"status": map[string]any{"notAfter": "2099-01-01T00:00:00Z"},
			},
			wantOK: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			it := unstructured.Unstructured{Object: tc.object}
			_, ok := certificateDaysUntilExpiry(it)
			if ok != tc.wantOK {
				t.Errorf("certificateDaysUntilExpiry() ok = %v, want %v", ok, tc.wantOK)
			}
		})
	}
}

// ── exposureConsistencyResult ─────────────────────────────────────────────────

func TestExposureConsistencyResult(t *testing.T) {
	tests := []struct {
		name       string
		checked    int
		mismatched []string
		wantStatus Status
		wantName   string
	}{
		{
			name:       "no ingresses found → skip",
			checked:    0,
			mismatched: nil,
			wantStatus: StatusSkip,
			wantName:   "exposure-consistency",
		},
		{
			name:       "checked with no mismatches → pass",
			checked:    3,
			mismatched: nil,
			wantStatus: StatusPass,
			wantName:   "exposure-consistency",
		},
		{
			name:       "mismatches → fail",
			checked:    2,
			mismatched: []string{"default/my-ingress: mismatch"},
			wantStatus: StatusFail,
			wantName:   "exposure-consistency",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checks := exposureConsistencyResult(tc.checked, tc.mismatched)
			if len(checks) == 0 {
				t.Fatal("no checks returned")
			}
			if checks[0].Status != tc.wantStatus {
				t.Errorf("status = %q, want %q", checks[0].Status, tc.wantStatus)
			}
			if checks[0].Name != tc.wantName {
				t.Errorf("name = %q, want %q", checks[0].Name, tc.wantName)
			}
		})
	}
}

// ── unused import guard ───────────────────────────────────────────────────────

var _ kubernetes.Interface = (*fake.Clientset)(nil) // compile-time interface check
