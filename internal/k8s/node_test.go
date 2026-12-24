package k8s

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ── NodeReadyStatus ───────────────────────────────────────────────────────────

func TestNodeReadyStatus(t *testing.T) {
	tests := []struct {
		name string
		node corev1.Node
		want string
	}{
		{
			name: "ready node",
			node: corev1.Node{
				Status: corev1.NodeStatus{
					Conditions: []corev1.NodeCondition{
						{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
					},
				},
			},
			want: "Ready",
		},
		{
			name: "not-ready node",
			node: corev1.Node{
				Status: corev1.NodeStatus{
					Conditions: []corev1.NodeCondition{
						{Type: corev1.NodeReady, Status: corev1.ConditionFalse},
					},
				},
			},
			want: "NotReady",
		},
		{
			name: "unknown condition status",
			node: corev1.Node{
				Status: corev1.NodeStatus{
					Conditions: []corev1.NodeCondition{
						{Type: corev1.NodeReady, Status: corev1.ConditionUnknown},
					},
				},
			},
			want: "NotReady",
		},
		{
			name: "no conditions at all",
			node: corev1.Node{},
			want: "Unknown",
		},
		{
			name: "ready condition preceded by other conditions",
			node: corev1.Node{
				Status: corev1.NodeStatus{
					Conditions: []corev1.NodeCondition{
						{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionFalse},
						{Type: corev1.NodeDiskPressure, Status: corev1.ConditionFalse},
						{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
					},
				},
			},
			want: "Ready",
		},
		{
			name: "only non-ready conditions, no NodeReady",
			node: corev1.Node{
				Status: corev1.NodeStatus{
					Conditions: []corev1.NodeCondition{
						{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionFalse},
					},
				},
			},
			want: "Unknown",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NodeReadyStatus(tc.node)
			if got != tc.want {
				t.Errorf("NodeReadyStatus() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── NodeRole ──────────────────────────────────────────────────────────────────

func TestNodeRole(t *testing.T) {
	tests := []struct {
		name string
		node corev1.Node
		want string
	}{
		{
			name: "control-plane label",
			node: corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"node-role.kubernetes.io/control-plane": "",
					},
				},
			},
			want: "control-plane",
		},
		{
			name: "master label (legacy)",
			node: corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"node-role.kubernetes.io/master": "",
					},
				},
			},
			want: "master",
		},
		{
			name: "control-plane beats master when both present",
			node: corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"node-role.kubernetes.io/control-plane": "",
						"node-role.kubernetes.io/master":        "",
					},
				},
			},
			want: "control-plane",
		},
		{
			name: "worker node — no role labels",
			node: corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"kubernetes.io/hostname": "worker-1",
					},
				},
			},
			want: "worker",
		},
		{
			name: "node with no labels at all",
			node: corev1.Node{},
			want: "worker",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NodeRole(tc.node)
			if got != tc.want {
				t.Errorf("NodeRole() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── NodeInternalIP ────────────────────────────────────────────────────────────

func TestNodeInternalIP(t *testing.T) {
	tests := []struct {
		name string
		node corev1.Node
		want string
	}{
		{
			name: "node with InternalIP",
			node: corev1.Node{
				Status: corev1.NodeStatus{
					Addresses: []corev1.NodeAddress{
						{Type: corev1.NodeInternalIP, Address: "192.168.1.100"},
					},
				},
			},
			want: "192.168.1.100",
		},
		{
			name: "node with ExternalIP only",
			node: corev1.Node{
				Status: corev1.NodeStatus{
					Addresses: []corev1.NodeAddress{
						{Type: corev1.NodeExternalIP, Address: "1.2.3.4"},
					},
				},
			},
			want: "?",
		},
		{
			name: "node with both ExternalIP and InternalIP",
			node: corev1.Node{
				Status: corev1.NodeStatus{
					Addresses: []corev1.NodeAddress{
						{Type: corev1.NodeExternalIP, Address: "1.2.3.4"},
						{Type: corev1.NodeInternalIP, Address: "10.0.0.1"},
					},
				},
			},
			want: "10.0.0.1",
		},
		{
			name: "node with no addresses",
			node: corev1.Node{},
			want: "?",
		},
		{
			name: "node with Hostname address type only",
			node: corev1.Node{
				Status: corev1.NodeStatus{
					Addresses: []corev1.NodeAddress{
						{Type: corev1.NodeHostName, Address: "worker-1"},
					},
				},
			},
			want: "?",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NodeInternalIP(tc.node)
			if got != tc.want {
				t.Errorf("NodeInternalIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── PodReady ──────────────────────────────────────────────────────────────────

func TestPodReady(t *testing.T) {
	tests := []struct {
		name string
		pod  corev1.Pod
		want string
	}{
		{
			name: "all containers ready",
			pod: corev1.Pod{
				Status: corev1.PodStatus{
					ContainerStatuses: []corev1.ContainerStatus{
						{Ready: true},
						{Ready: true},
					},
				},
			},
			want: "2/2",
		},
		{
			name: "some containers not ready",
			pod: corev1.Pod{
				Status: corev1.PodStatus{
					ContainerStatuses: []corev1.ContainerStatus{
						{Ready: true},
						{Ready: false},
						{Ready: false},
					},
				},
			},
			want: "1/3",
		},
		{
			name: "no containers at all",
			pod:  corev1.Pod{},
			want: "0/0",
		},
		{
			name: "single container not ready",
			pod: corev1.Pod{
				Status: corev1.PodStatus{
					ContainerStatuses: []corev1.ContainerStatus{
						{Ready: false},
					},
				},
			},
			want: "0/1",
		},
		{
			name: "single container ready",
			pod: corev1.Pod{
				Status: corev1.PodStatus{
					ContainerStatuses: []corev1.ContainerStatus{
						{Ready: true},
					},
				},
			},
			want: "1/1",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PodReady(tc.pod)
			if got != tc.want {
				t.Errorf("PodReady() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── PodRestarts ───────────────────────────────────────────────────────────────

func TestPodRestarts(t *testing.T) {
	tests := []struct {
		name string
		pod  corev1.Pod
		want int32
	}{
		{
			name: "no containers",
			pod:  corev1.Pod{},
			want: 0,
		},
		{
			name: "no restarts",
			pod: corev1.Pod{
				Status: corev1.PodStatus{
					ContainerStatuses: []corev1.ContainerStatus{
						{RestartCount: 0},
						{RestartCount: 0},
					},
				},
			},
			want: 0,
		},
		{
			name: "restarts on single container",
			pod: corev1.Pod{
				Status: corev1.PodStatus{
					ContainerStatuses: []corev1.ContainerStatus{
						{RestartCount: 5},
					},
				},
			},
			want: 5,
		},
		{
			name: "restarts summed across multiple containers",
			pod: corev1.Pod{
				Status: corev1.PodStatus{
					ContainerStatuses: []corev1.ContainerStatus{
						{RestartCount: 3},
						{RestartCount: 7},
						{RestartCount: 1},
					},
				},
			},
			want: 11,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PodRestarts(tc.pod)
			if got != tc.want {
				t.Errorf("PodRestarts() = %d, want %d", got, tc.want)
			}
		})
	}
}
