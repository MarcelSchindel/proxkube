package health

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

// ── Truncate ──────────────────────────────────────────────────────────────────

func TestTruncate(t *testing.T) {
	tests := []struct {
		name string
		s    string
		n    int
		want string
	}{
		{"longer than n", "hello world", 5, "hello"},
		{"exactly n", "hello", 5, "hello"},
		{"shorter than n", "hi", 10, "hi"},
		{"n=0", "hello", 0, ""},
		{"empty string", "", 5, ""},
		{"empty string n=0", "", 0, ""},
		{"unicode safe (byte slice)", "abc", 2, "ab"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Truncate(tc.s, tc.n)
			if got != tc.want {
				t.Errorf("Truncate(%q, %d) = %q, want %q", tc.s, tc.n, got, tc.want)
			}
		})
	}
}

// ── EnvString ─────────────────────────────────────────────────────────────────

func TestEnvString(t *testing.T) {
	tests := []struct {
		name   string
		rawEnv map[string]string
		key    string
		want   string
	}{
		{"key exists", map[string]string{"FOO": "bar"}, "FOO", "bar"},
		{"key missing", map[string]string{"FOO": "bar"}, "BAZ", ""},
		{"nil map", nil, "FOO", ""},
		{"empty map", map[string]string{}, "FOO", ""},
		{"empty value", map[string]string{"FOO": ""}, "FOO", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EnvString(tc.rawEnv, tc.key)
			if got != tc.want {
				t.Errorf("EnvString(%v, %q) = %q, want %q", tc.rawEnv, tc.key, got, tc.want)
			}
		})
	}
}

// ── EnvBool ───────────────────────────────────────────────────────────────────

func TestEnvBool(t *testing.T) {
	tests := []struct {
		name   string
		rawEnv map[string]string
		key    string
		def    bool
		want   bool
	}{
		{"true value", map[string]string{"FLAG": "true"}, "FLAG", false, true},
		{"TRUE uppercase", map[string]string{"FLAG": "TRUE"}, "FLAG", false, true},
		{"false value", map[string]string{"FLAG": "false"}, "FLAG", true, false},
		{"FALSE uppercase", map[string]string{"FLAG": "FALSE"}, "FLAG", true, false},
		{"non-true value returns false", map[string]string{"FLAG": "yes"}, "FLAG", true, false},
		{"non-true value 1 returns false", map[string]string{"FLAG": "1"}, "FLAG", true, false},
		{"missing key uses default true", map[string]string{}, "FLAG", true, true},
		{"missing key uses default false", map[string]string{}, "FLAG", false, false},
		{"nil map uses default", nil, "FLAG", true, true},
		{"whitespace around true", map[string]string{"FLAG": "  true  "}, "FLAG", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EnvBool(tc.rawEnv, tc.key, tc.def)
			if got != tc.want {
				t.Errorf("EnvBool(%v, %q, %v) = %v, want %v", tc.rawEnv, tc.key, tc.def, got, tc.want)
			}
		})
	}
}

// ── PublicHTTPOK ──────────────────────────────────────────────────────────────

func TestPublicHTTPOK(t *testing.T) {
	tests := []struct {
		code string
		want bool
	}{
		{"200", true},
		{"201", true},
		{"301", true},
		{"302", true},
		{"404", true},
		{"499", true},
		{"500", false},
		{"503", false},
		{"000", false},
		{"", false},
		{"abc", false},
		{"1xx", false},
		{"99", false},  // below 100
		{"100", true},  // exactly 100
		{"499", true},  // upper edge of OK range
		{"500", false}, // first 5xx
	}
	for _, tc := range tests {
		t.Run("code="+tc.code, func(t *testing.T) {
			got := PublicHTTPOK(tc.code)
			if got != tc.want {
				t.Errorf("PublicHTTPOK(%q) = %v, want %v", tc.code, got, tc.want)
			}
		})
	}
}

// ── HTTPInRange ───────────────────────────────────────────────────────────────

func TestHTTPInRange(t *testing.T) {
	tests := []struct {
		name string
		code string
		lo   int
		hi   int
		want bool
	}{
		{"in range 200-299", "200", 200, 299, true},
		{"in range upper bound", "299", 200, 299, true},
		{"below range", "199", 200, 299, false},
		{"above range", "300", 200, 299, false},
		{"exact match single value", "404", 404, 404, true},
		{"empty code", "", 200, 299, false},
		{"000 code", "000", 200, 299, false},
		{"non-numeric code", "abc", 200, 299, false},
		{"wide range 200-599", "500", 200, 599, true},
		{"wide range lower bound", "200", 200, 599, true},
		{"below wide range", "100", 200, 599, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := HTTPInRange(tc.code, tc.lo, tc.hi)
			if got != tc.want {
				t.Errorf("HTTPInRange(%q, %d, %d) = %v, want %v", tc.code, tc.lo, tc.hi, got, tc.want)
			}
		})
	}
}

// ── GroupByCategory ───────────────────────────────────────────────────────────

func TestGroupByCategory(t *testing.T) {
	rows := []AddonRawResult{
		{Check: AddonCheck{Label: "Traefik", Category: "Infrastructure"}, Pods: "1/1", HTTP: "200", OK: true},
		{Check: AddonCheck{Label: "Longhorn", Category: "Storage"}, Pods: "3/3", HTTP: "200", OK: true},
		{Check: AddonCheck{Label: "Grafana", Category: "Observability"}, Pods: "1/1", HTTP: "200", OK: true},
		{Check: AddonCheck{Label: "MetalLB", Category: "Infrastructure"}, Pods: "2/2", HTTP: "—", OK: true},
	}

	cats := GroupByCategory(rows)

	// Infrastructure and Storage and Observability should appear; order follows categoryOrder.
	if len(cats) != 3 {
		t.Fatalf("expected 3 categories, got %d: %v", len(cats), cats)
	}
	if cats[0].Name != "Infrastructure" {
		t.Errorf("cats[0].Name = %q, want Infrastructure", cats[0].Name)
	}
	if len(cats[0].Items) != 2 {
		t.Errorf("Infrastructure should have 2 items, got %d", len(cats[0].Items))
	}
	if cats[1].Name != "Storage" {
		t.Errorf("cats[1].Name = %q, want Storage", cats[1].Name)
	}
	if len(cats[1].Items) != 1 {
		t.Errorf("Storage should have 1 item, got %d", len(cats[1].Items))
	}
	if cats[2].Name != "Observability" {
		t.Errorf("cats[2].Name = %q, want Observability", cats[2].Name)
	}
}

func TestGroupByCategoryEmpty(t *testing.T) {
	cats := GroupByCategory(nil)
	if len(cats) != 0 {
		t.Errorf("expected no categories for nil input, got %d", len(cats))
	}
}

func TestGroupByCategoryUnknownCategorySkipped(t *testing.T) {
	rows := []AddonRawResult{
		{Check: AddonCheck{Label: "Mystery", Category: "Unknown"}, Pods: "1/1", HTTP: "200", OK: true},
	}
	cats := GroupByCategory(rows)
	if len(cats) != 0 {
		t.Errorf("unknown category should be omitted, got %d cats", len(cats))
	}
}

func TestGroupByCategoryItemFields(t *testing.T) {
	rows := []AddonRawResult{
		{
			Check: AddonCheck{Label: "ArgoCD", Category: "GitOps & Dev", URL: "https://argocd.example.com"},
			Pods:  "2/2",
			HTTP:  "200",
			OK:    true,
		},
	}
	cats := GroupByCategory(rows)
	if len(cats) != 1 {
		t.Fatalf("expected 1 category, got %d", len(cats))
	}
	item := cats[0].Items[0]
	if item.Label != "ArgoCD" {
		t.Errorf("Label = %q, want ArgoCD", item.Label)
	}
	if item.Pods != "2/2" {
		t.Errorf("Pods = %q, want 2/2", item.Pods)
	}
	if item.HTTP != "200" {
		t.Errorf("HTTP = %q, want 200", item.HTTP)
	}
	if item.URL != "https://argocd.example.com" {
		t.Errorf("URL = %q, want https://argocd.example.com", item.URL)
	}
	if !item.OK {
		t.Error("OK should be true")
	}
}

// ── APIServerHealthy ──────────────────────────────────────────────────────────

func TestAPIServerHealthy(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    bool
	}{
		{
			name: "healthy — 200 OK",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			},
			want: true,
		},
		{
			name: "unhealthy — 500 Internal Server Error",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			want: false,
		},
		{
			name: "unhealthy — 503 Service Unavailable",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusServiceUnavailable)
			},
			want: false,
		},
		{
			name: "healthy — 204 No Content (still 2xx)",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			},
			want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()

			transport := &http.Transport{} // plain HTTP, no TLS needed for httptest
			got := APIServerHealthy(context.Background(), srv.URL, transport)
			if got != tc.want {
				t.Errorf("APIServerHealthy(%q) = %v, want %v", srv.URL, got, tc.want)
			}
		})
	}
}

func TestAPIServerHealthyConnectionRefused(t *testing.T) {
	// Use a server that is immediately closed so the connection is refused.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // close before the request

	transport := &http.Transport{}
	got := APIServerHealthy(context.Background(), url, transport)
	if got {
		t.Error("expected false for connection-refused, got true")
	}
}

func TestAPIServerHealthyBadURL(t *testing.T) {
	transport := &http.Transport{}
	got := APIServerHealthy(context.Background(), "://bad-url", transport)
	if got {
		t.Error("expected false for malformed URL, got true")
	}
}

// ── PodsStatus ────────────────────────────────────────────────────────────────

func TestPodsStatus(t *testing.T) {
	tests := []struct {
		name      string
		pods      []corev1.Pod
		ns        string
		isCronJob bool
		wantStr   string
		wantOK    bool
	}{
		{
			name:    "no pods in namespace",
			pods:    []corev1.Pod{},
			ns:      "myapp",
			wantStr: "0/0",
			wantOK:  false,
		},
		{
			name: "all pods running and ready",
			pods: []corev1.Pod{
				makeRunningReadyPod("pod-1", "myapp"),
				makeRunningReadyPod("pod-2", "myapp"),
			},
			ns:      "myapp",
			wantStr: "2/2",
			wantOK:  true,
		},
		{
			name: "one pod not ready",
			pods: []corev1.Pod{
				makeRunningReadyPod("pod-1", "myapp"),
				makeRunningNotReadyPod("pod-2", "myapp"),
			},
			ns:      "myapp",
			wantStr: "1/2",
			wantOK:  false,
		},
		{
			name: "all succeeded pods — cron workload",
			pods: []corev1.Pod{
				makeSucceededPod("job-1", "myapp"),
				makeSucceededPod("job-2", "myapp"),
			},
			ns:      "myapp",
			wantStr: "cron",
			wantOK:  true,
		},
		{
			name: "failed pod present",
			pods: []corev1.Pod{
				makeFailedPod("pod-bad", "myapp"),
			},
			ns:      "myapp",
			wantStr: "0/0",
			wantOK:  false,
		},
		{
			name: "pods in different namespace are ignored",
			pods: []corev1.Pod{
				makeRunningReadyPod("pod-1", "other-ns"),
			},
			ns:      "myapp",
			wantStr: "0/0",
			wantOK:  false,
		},
		{
			name:      "cronjob addon with no pods but cronjob exists — healthy",
			pods:      []corev1.Pod{},
			ns:        "renovate",
			isCronJob: true,
			wantStr:   "cron",
			wantOK:    true,
		},
		{
			name:      "cronjob addon with no pods and no cronjob — unhealthy",
			pods:      []corev1.Pod{},
			ns:        "myapp",
			isCronJob: true,
			wantStr:   "0/0",
			wantOK:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			objs := make([]runtime.Object, len(tc.pods))
			for i := range tc.pods {
				p := tc.pods[i]
				objs[i] = &p
			}
			if tc.isCronJob && tc.wantOK {
				objs = append(objs, &batchv1.CronJob{
					ObjectMeta: metav1.ObjectMeta{Name: "renovate", Namespace: tc.ns},
				})
			}
			client := fake.NewSimpleClientset(objs...)

			gotStr, gotOK := PodsStatus(context.Background(), client, tc.ns, tc.isCronJob)
			if gotStr != tc.wantStr {
				t.Errorf("PodsStatus() string = %q, want %q", gotStr, tc.wantStr)
			}
			if gotOK != tc.wantOK {
				t.Errorf("PodsStatus() ok = %v, want %v", gotOK, tc.wantOK)
			}
		})
	}
}

// ── pod builder helpers ───────────────────────────────────────────────────────

func makeRunningReadyPod(name, ns string) corev1.Pod {
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{
				{Ready: true},
			},
		},
	}
}

func makeRunningNotReadyPod(name, ns string) corev1.Pod {
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{
				{Ready: false},
			},
		},
	}
}

func makeSucceededPod(name, ns string) corev1.Pod {
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Status:     corev1.PodStatus{Phase: corev1.PodSucceeded},
	}
}

func makeFailedPod(name, ns string) corev1.Pod {
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Status:     corev1.PodStatus{Phase: corev1.PodFailed},
	}
}

// ── KyvernoSummaryLine ────────────────────────────────────────────────────────

func TestKyvernoSummaryLine(t *testing.T) {
	tests := []struct {
		name    string
		pass    int
		fail    int
		warn    int
		reports int
		want    string
	}{
		{"no reports", 0, 0, 0, 0, "No PolicyReports yet (background scan pending)"},
		{"failures present", 5, 2, 0, 3, "⚠  2 violation(s)  5 passed · 0 warned · 3 reports"},
		{"warnings only", 10, 0, 1, 2, "⚠  1 warning(s)  10 passed · 2 reports"},
		{"all passing", 42, 0, 0, 5, "✓  No violations  42 rules passed · 5 reports"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := KyvernoSummaryLine(tc.pass, tc.fail, tc.warn, tc.reports)
			if got != tc.want {
				t.Errorf("KyvernoSummaryLine(%d,%d,%d,%d) = %q, want %q",
					tc.pass, tc.fail, tc.warn, tc.reports, got, tc.want)
			}
		})
	}
}
