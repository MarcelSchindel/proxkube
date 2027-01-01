package scale

import (
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ── workerName ────────────────────────────────────────────────────────────────

func TestWorkerName(t *testing.T) {
	tests := []struct {
		cluster string
		idx     int
		want    string
	}{
		{"mycluster", 1, "mycluster-worker-1"},
		{"mycluster", 2, "mycluster-worker-2"},
		{"mycluster", 10, "mycluster-worker-10"},
		{"prod", 3, "prod-worker-3"},
		{"dev-cluster", 1, "dev-cluster-worker-1"},
	}
	for _, tc := range tests {
		t.Run(tc.want, func(t *testing.T) {
			got := workerName(tc.cluster, tc.idx)
			if got != tc.want {
				t.Errorf("workerName(%q, %d) = %q, want %q", tc.cluster, tc.idx, got, tc.want)
			}
		})
	}
}

// ── workerPrefix ──────────────────────────────────────────────────────────────

func TestWorkerPrefix(t *testing.T) {
	tests := []struct {
		cluster string
		want    string
	}{
		{"mycluster", "mycluster-worker-"},
		{"prod", "prod-worker-"},
		{"dev-env", "dev-env-worker-"},
	}
	for _, tc := range tests {
		t.Run(tc.cluster, func(t *testing.T) {
			got := workerPrefix(tc.cluster)
			if got != tc.want {
				t.Errorf("workerPrefix(%q) = %q, want %q", tc.cluster, got, tc.want)
			}
		})
	}
}

// ── tailLines ─────────────────────────────────────────────────────────────────

func TestTailLines(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		maxLines int
		want     []string
	}{
		{
			"exactly maxLines",
			"a\nb\nc",
			3,
			[]string{"a", "b", "c"},
		},
		{
			"more than maxLines returns last N",
			"a\nb\nc\nd\ne",
			3,
			[]string{"c", "d", "e"},
		},
		{
			"fewer than maxLines",
			"a\nb",
			5,
			[]string{"a", "b"},
		},
		{
			"empty string",
			"",
			5,
			nil,
		},
		{
			"maxLines 0 returns nil",
			"a\nb\nc",
			0,
			nil,
		},
		{
			"blank lines are skipped",
			"a\n\n\nb",
			5,
			[]string{"a", "b"},
		},
		{
			"windows line endings",
			"a\r\nb\r\nc",
			5,
			[]string{"a", "b", "c"},
		},
		{
			"whitespace-only lines skipped",
			"a\n   \nb",
			5,
			[]string{"a", "b"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tailLines(tc.input, tc.maxLines)
			if len(got) != len(tc.want) {
				t.Fatalf("tailLines len=%d, want %d. got=%v, want=%v", len(got), len(tc.want), got, tc.want)
			}
			for i, v := range got {
				if v != tc.want[i] {
					t.Errorf("tailLines[%d] = %q, want %q", i, v, tc.want[i])
				}
			}
		})
	}
}

// ── shellEscape ───────────────────────────────────────────────────────────────

func TestShellEscape(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			"simple string",
			"hello world",
			"'hello world'",
		},
		{
			"string with single quote",
			"it's",
			`'it'\''s'`,
		},
		{
			"empty string",
			"",
			"''",
		},
		{
			"string with special chars",
			"$HOME/foo; rm -rf /",
			"'$HOME/foo; rm -rf /'",
		},
		{
			"multiple single quotes",
			"a'b'c",
			`'a'\''b'\''c'`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := shellEscape(tc.input)
			if got != tc.want {
				t.Errorf("shellEscape(%q) = %q, want %q", tc.input, got, tc.want)
			}
			// Sanity: must start and end with single quote
			if !strings.HasPrefix(got, "'") || !strings.HasSuffix(got, "'") {
				t.Errorf("shellEscape result %q must be wrapped in single quotes", got)
			}
		})
	}
}

// ── expandHome ────────────────────────────────────────────────────────────────

func TestExpandHome(t *testing.T) {
	t.Setenv("HOME", "/home/testuser")

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"tilde prefix", "~/keys/id_rsa.pub", "/home/testuser/keys/id_rsa.pub"},
		{"tilde alone", "~", "/home/testuser"},
		{"$HOME prefix", "$HOME/keys/id_rsa.pub", "/home/testuser/keys/id_rsa.pub"},
		{"absolute path untouched", "/etc/hosts", "/etc/hosts"},
		{"relative path untouched", "relative/path", "relative/path"},
		{"no special prefix", "plain", "plain"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := expandHome(tc.input)
			if got != tc.want {
				t.Errorf("expandHome(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestExpandHome_EmptyHOME(t *testing.T) {
	t.Setenv("HOME", "")
	got := expandHome("~/foo")
	if got != "~/foo" {
		t.Errorf("expandHome(\"~/foo\") with empty HOME = %q, want \"~/foo\"", got)
	}
}

// ── isProxmoxLockError ────────────────────────────────────────────────────────

func TestIsProxmoxLockError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil error", nil, false},
		{"can't lock message", errors.New("can't lock file /var/lock/qemu-server/lock-200.conf"), true},
		{"lock file message", errors.New("lock file /tmp/qemu.lock busy"), true},
		{"lock + timeout", errors.New("qemu lock timeout exceeded"), true},
		{"unrelated error", errors.New("some other error"), false},
		{"connection refused", errors.New("connection refused"), false},
		{"lock and timeout together", errors.New("acquire lock timeout"), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := isProxmoxLockError(tc.err)
			if got != tc.want {
				t.Errorf("isProxmoxLockError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// ── buildCloudInitParams ──────────────────────────────────────────────────────

func TestBuildCloudInitParams(t *testing.T) {
	tests := []struct {
		name      string
		cores     int
		memory    int
		cpuType   string
		ipConfig  string
		user      string
		dns       string
		wantVals  map[string]string
		wantNoDNS bool
	}{
		{
			name:     "full params with dns",
			cores:    4,
			memory:   8192,
			cpuType:  "host",
			ipConfig: "ip=192.168.1.10/24,gw=192.168.1.1",
			user:     "ubuntu",
			dns:      "8.8.8.8",
			wantVals: map[string]string{
				"cores":        "4",
				"memory":       "8192",
				"cpu":          "host",
				"ipconfig0":    "ip=192.168.1.10/24,gw=192.168.1.1",
				"ciuser":       "ubuntu",
				"agent":        "enabled=1,freeze-fs-on-backup=0",
				"nameserver":   "8.8.8.8",
				"searchdomain": "local",
			},
		},
		{
			name:     "no dns — nameserver not set",
			cores:    2,
			memory:   4096,
			cpuType:  "kvm64",
			ipConfig: "ip=10.0.0.5/24",
			user:     "root",
			dns:      "",
			wantVals: map[string]string{
				"cores":     "2",
				"memory":    "4096",
				"cpu":       "kvm64",
				"ipconfig0": "ip=10.0.0.5/24",
				"ciuser":    "root",
				"agent":     "enabled=1,freeze-fs-on-backup=0",
			},
			wantNoDNS: true,
		},
		{
			name:     "whitespace in cpuType and user is trimmed",
			cores:    1,
			memory:   2048,
			cpuType:  "  host  ",
			ipConfig: "ip=10.0.0.1/24",
			user:     "  ubuntu  ",
			dns:      "",
			wantVals: map[string]string{
				"cpu":    "host",
				"ciuser": "ubuntu",
			},
			wantNoDNS: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildCloudInitParams(tc.cores, tc.memory, tc.cpuType, tc.ipConfig, tc.user, tc.dns)
			for k, wantV := range tc.wantVals {
				if gotV, ok := got[k]; !ok {
					t.Errorf("key %q missing from result", k)
				} else if gotV != wantV {
					t.Errorf("params[%q] = %q, want %q", k, gotV, wantV)
				}
			}
			if tc.wantNoDNS {
				if _, ok := got["nameserver"]; ok {
					t.Errorf("nameserver should not be set when dns is empty, got %q", got["nameserver"])
				}
				if _, ok := got["searchdomain"]; ok {
					t.Errorf("searchdomain should not be set when dns is empty")
				}
			}
		})
	}
}

// ── parseK8sWorkerNodes ───────────────────────────────────────────────────────

func makeNode(name string, isCP bool, ready bool) corev1.Node {
	n := corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: map[string]string{},
		},
	}
	if isCP {
		n.Labels["node-role.kubernetes.io/control-plane"] = ""
	}
	if ready {
		n.Status.Conditions = []corev1.NodeCondition{
			{Type: "Ready", Status: "True"},
		}
	} else {
		n.Status.Conditions = []corev1.NodeCondition{
			{Type: "Ready", Status: "False"},
		}
	}
	return n
}

func TestParseK8sWorkerNodes(t *testing.T) {
	prefix := "mycluster-worker-"
	nodes := []corev1.Node{
		makeNode("mycluster-cp-1", true, true),       // control-plane — skip
		makeNode("mycluster-worker-1", false, true),  // worker 1 — Ready
		makeNode("mycluster-worker-2", false, false), // worker 2 — NotReady
		makeNode("mycluster-worker-3", false, true),  // worker 3 — Ready
		makeNode("unrelated-node", false, true),      // worker but no prefix match
	}

	k8sStatus, discovered := parseK8sWorkerNodes(nodes, prefix)

	// CP should not appear
	if _, ok := k8sStatus["mycluster-cp-1"]; ok {
		t.Error("control-plane node should not be in k8sStatus")
	}

	// Workers should appear
	wantStatus := map[string]string{
		"mycluster-worker-1": "Ready",
		"mycluster-worker-2": "NotReady",
		"mycluster-worker-3": "Ready",
		"unrelated-node":     "Ready",
	}
	for name, wantSt := range wantStatus {
		if got, ok := k8sStatus[name]; !ok {
			t.Errorf("k8sStatus[%q] missing", name)
		} else if got != wantSt {
			t.Errorf("k8sStatus[%q] = %q, want %q", name, got, wantSt)
		}
	}

	// discovered should contain indexes 1,2,3 (prefix-matching workers only)
	for _, idx := range []int{1, 2, 3} {
		if !discovered[idx] {
			t.Errorf("discovered[%d] should be true", idx)
		}
	}
	// unrelated-node should NOT be in discovered (no prefix match)
	if len(discovered) != 3 {
		t.Errorf("discovered has %d entries, want 3 (workers 1,2,3 only)", len(discovered))
	}
}

func TestParseK8sWorkerNodes_Empty(t *testing.T) {
	k8sStatus, discovered := parseK8sWorkerNodes(nil, "cluster-worker-")
	if len(k8sStatus) != 0 {
		t.Errorf("expected empty k8sStatus, got %v", k8sStatus)
	}
	if len(discovered) != 0 {
		t.Errorf("expected empty discovered, got %v", discovered)
	}
}

// ── isWorkerNode ──────────────────────────────────────────────────────────────

func TestIsWorkerNode(t *testing.T) {
	tests := []struct {
		name   string
		node   corev1.Node
		wantWk bool
	}{
		{
			"no labels — is worker",
			corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{}}},
			true,
		},
		{
			"control-plane label — not worker",
			corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{
				"node-role.kubernetes.io/control-plane": "",
			}}},
			false,
		},
		{
			"master label — not worker",
			corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{
				"node-role.kubernetes.io/master": "",
			}}},
			false,
		},
		{
			"unrelated label — is worker",
			corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{
				"app": "nginx",
			}}},
			true,
		},
		{
			"nil labels — is worker",
			corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: nil}},
			true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := isWorkerNode(tc.node)
			if got != tc.wantWk {
				t.Errorf("isWorkerNode() = %v, want %v", got, tc.wantWk)
			}
		})
	}
}

// ── nodeReadyStr ──────────────────────────────────────────────────────────────

func TestNodeReadyStr(t *testing.T) {
	tests := []struct {
		name       string
		conditions []corev1.NodeCondition
		want       string
	}{
		{
			"ready node",
			[]corev1.NodeCondition{{Type: "Ready", Status: "True"}},
			"Ready",
		},
		{
			"not ready node",
			[]corev1.NodeCondition{{Type: "Ready", Status: "False"}},
			"NotReady",
		},
		{
			"unknown condition",
			[]corev1.NodeCondition{{Type: "Ready", Status: "Unknown"}},
			"NotReady",
		},
		{
			"no conditions",
			nil,
			"NotReady",
		},
		{
			"multiple conditions — ready among them",
			[]corev1.NodeCondition{
				{Type: "MemoryPressure", Status: "False"},
				{Type: "Ready", Status: "True"},
			},
			"Ready",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := corev1.Node{}
			node.Status.Conditions = tc.conditions
			got := nodeReadyStr(node)
			if got != tc.want {
				t.Errorf("nodeReadyStr() = %q, want %q", got, tc.want)
			}
		})
	}
}
