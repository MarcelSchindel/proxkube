package pods

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// helper: build a minimal corev1.Pod
func makePod(name, ns string, phase corev1.PodPhase) corev1.Pod {
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:              name,
			Namespace:         ns,
			CreationTimestamp: metav1.Time{Time: time.Now()},
		},
		Spec: corev1.PodSpec{
			NodeName: "node-1",
		},
		Status: corev1.PodStatus{
			Phase: phase,
		},
	}
}

// ── ToPodHealthRow ────────────────────────────────────────────────────────────

func TestToPodHealthRow_RunningHealthy(t *testing.T) {
	pod := makePod("nginx", "default", corev1.PodRunning)
	// Running + no restarts + no waiting containers → should NOT appear
	_, ok := ToPodHealthRow(pod)
	if ok {
		t.Error("healthy running pod should not appear in health view (ok=false expected)")
	}
}

func TestToPodHealthRow_FailedPod(t *testing.T) {
	pod := makePod("bad-pod", "default", corev1.PodFailed)
	row, ok := ToPodHealthRow(pod)
	if !ok {
		t.Fatal("failed pod should appear in health view (ok=true expected)")
	}
	if row.Name != "bad-pod" {
		t.Errorf("row.Name = %q, want \"bad-pod\"", row.Name)
	}
	if row.Phase != "Failed" {
		t.Errorf("row.Phase = %q, want \"Failed\"", row.Phase)
	}
}

func TestToPodHealthRow_PendingPod(t *testing.T) {
	pod := makePod("pending-pod", "kube-system", corev1.PodPending)
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{
			Name: "app",
			State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{
					Reason:  "ContainerCreating",
					Message: "waiting for image",
				},
			},
		},
	}
	row, ok := ToPodHealthRow(pod)
	if !ok {
		t.Fatal("pending pod should appear in health view")
	}
	if row.Reason != "ContainerCreating" {
		t.Errorf("row.Reason = %q, want \"ContainerCreating\"", row.Reason)
	}
	if row.Namespace != "kube-system" {
		t.Errorf("row.Namespace = %q, want \"kube-system\"", row.Namespace)
	}
}

func TestToPodHealthRow_OOMKilledPod(t *testing.T) {
	pod := makePod("oomkilled-pod", "production", corev1.PodRunning)
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{
			Name:         "app",
			RestartCount: 3,
			State: corev1.ContainerState{
				Terminated: &corev1.ContainerStateTerminated{
					Reason:   "OOMKilled",
					ExitCode: 137,
				},
			},
		},
	}
	row, ok := ToPodHealthRow(pod)
	if !ok {
		t.Fatal("OOMKilled pod (running phase, terminated reason) should appear in health view")
	}
	if row.Reason != "OOMKilled" {
		t.Errorf("row.Reason = %q, want \"OOMKilled\"", row.Reason)
	}
}

func TestToPodHealthRow_CrashLoopingPod(t *testing.T) {
	pod := makePod("crash-pod", "default", corev1.PodRunning)
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{
			Name:         "app",
			RestartCount: 10,
			State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{
					Reason: "CrashLoopBackOff",
				},
			},
		},
	}
	row, ok := ToPodHealthRow(pod)
	if !ok {
		t.Fatal("crash-looping pod should appear in health view")
	}
	if row.Reason != "CrashLoopBackOff" {
		t.Errorf("row.Reason = %q, want \"CrashLoopBackOff\"", row.Reason)
	}
	if row.Restarts != 10 {
		t.Errorf("row.Restarts = %d, want 10", row.Restarts)
	}
}

func TestToPodHealthRow_SucceededPod(t *testing.T) {
	pod := makePod("completed-job", "jobs", corev1.PodSucceeded)
	_, ok := ToPodHealthRow(pod)
	if ok {
		t.Error("succeeded pod should not appear in health view")
	}
}

func TestToPodHealthRow_RunningHighRestarts(t *testing.T) {
	pod := makePod("flapping", "default", corev1.PodRunning)
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{Name: "app", RestartCount: 5},
	}
	_, ok := ToPodHealthRow(pod)
	if !ok {
		t.Error("running pod with >=5 restarts should appear in health view")
	}
}

func TestToPodHealthRow_RunningFourRestarts_NotShown(t *testing.T) {
	pod := makePod("stable-ish", "default", corev1.PodRunning)
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{Name: "app", RestartCount: 4},
	}
	_, ok := ToPodHealthRow(pod)
	if ok {
		t.Error("running pod with <5 restarts and no reason should NOT appear in health view")
	}
}

// ── PodNeedsDisplay ───────────────────────────────────────────────────────────

func TestPodNeedsDisplay(t *testing.T) {
	tests := []struct {
		name     string
		row      HealthRow
		phase    corev1.PodPhase
		wantShow bool
	}{
		{
			"succeeded never shows",
			HealthRow{},
			corev1.PodSucceeded,
			false,
		},
		{
			"running no restarts no reason — healthy",
			HealthRow{Restarts: 0, Reason: ""},
			corev1.PodRunning,
			false,
		},
		{
			"running exactly 5 restarts — shows",
			HealthRow{Restarts: 5, Reason: ""},
			corev1.PodRunning,
			true,
		},
		{
			"running 4 restarts but has reason — shows",
			HealthRow{Restarts: 4, Reason: "CrashLoopBackOff"},
			corev1.PodRunning,
			true,
		},
		{
			"failed always shows",
			HealthRow{},
			corev1.PodFailed,
			true,
		},
		{
			"pending always shows",
			HealthRow{},
			corev1.PodPending,
			true,
		},
		{
			"unknown phase — no restarts no reason — not shown",
			HealthRow{Restarts: 2, Reason: ""},
			corev1.PodPhase("Unknown"),
			false,
		},
		{
			"unknown phase — has reason — shows",
			HealthRow{Restarts: 0, Reason: "Evicted"},
			corev1.PodPhase("Unknown"),
			true,
		},
		{
			"unknown phase — 3+ restarts — shows",
			HealthRow{Restarts: 3, Reason: ""},
			corev1.PodPhase("Unknown"),
			true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PodNeedsDisplay(tc.row, tc.phase)
			if got != tc.wantShow {
				t.Errorf("PodNeedsDisplay(%+v, %q) = %v, want %v", tc.row, tc.phase, got, tc.wantShow)
			}
		})
	}
}

// ── AccumulateContainerStatuses ───────────────────────────────────────────────

func TestAccumulateContainerStatuses_MultipleContainers(t *testing.T) {
	pod := makePod("multi", "default", corev1.PodRunning)
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{Name: "sidecar", RestartCount: 2},
		{Name: "app", RestartCount: 3},
	}

	row := HealthRow{}
	AccumulateContainerStatuses(&row, pod)
	if row.Restarts != 5 {
		t.Errorf("Restarts = %d, want 5", row.Restarts)
	}
}

func TestAccumulateContainerStatuses_WaitingContainer(t *testing.T) {
	pod := makePod("waiting", "default", corev1.PodPending)
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{
			Name: "app",
			State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{
					Reason:  "ImagePullBackOff",
					Message: "Back-off pulling image",
				},
			},
		},
	}

	row := HealthRow{}
	AccumulateContainerStatuses(&row, pod)
	if row.Reason != "ImagePullBackOff" {
		t.Errorf("Reason = %q, want \"ImagePullBackOff\"", row.Reason)
	}
	if row.Message != "Back-off pulling image" {
		t.Errorf("Message = %q, want \"Back-off pulling image\"", row.Message)
	}
}

func TestAccumulateContainerStatuses_InitContainerWaiting(t *testing.T) {
	pod := makePod("initwait", "default", corev1.PodPending)
	pod.Status.InitContainerStatuses = []corev1.ContainerStatus{
		{
			Name: "init",
			State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{
					Reason: "PodInitializing",
				},
			},
		},
	}
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{
			Name: "app",
			State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{
					Reason: "ContainerCreating",
				},
			},
		},
	}

	row := HealthRow{}
	AccumulateContainerStatuses(&row, pod)

	// init container reason should take precedence (set first)
	if row.Reason != "Init:PodInitializing" {
		t.Errorf("Reason = %q, want \"Init:PodInitializing\"", row.Reason)
	}
}

func TestAccumulateContainerStatuses_TerminatedReason(t *testing.T) {
	pod := makePod("terminated", "default", corev1.PodRunning)
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{
			Name: "app",
			State: corev1.ContainerState{
				Terminated: &corev1.ContainerStateTerminated{
					Reason:   "Error",
					ExitCode: 1,
				},
			},
		},
	}

	row := HealthRow{}
	AccumulateContainerStatuses(&row, pod)
	if row.Reason != "Error" {
		t.Errorf("Reason = %q, want \"Error\"", row.Reason)
	}
}

func TestAccumulateContainerStatuses_ReasonNotOverwritten(t *testing.T) {
	// First container sets reason; second should not overwrite it.
	pod := makePod("multi-reason", "default", corev1.PodRunning)
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{
			Name: "first",
			State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{Reason: "FirstReason"},
			},
		},
		{
			Name: "second",
			State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{Reason: "SecondReason"},
			},
		},
	}

	row := HealthRow{}
	AccumulateContainerStatuses(&row, pod)
	if row.Reason != "FirstReason" {
		t.Errorf("Reason = %q, want \"FirstReason\" (first-wins policy)", row.Reason)
	}
}

func TestAccumulateContainerStatuses_EmptyPod(t *testing.T) {
	pod := makePod("empty", "default", corev1.PodRunning)
	row := HealthRow{}
	AccumulateContainerStatuses(&row, pod)
	if row.Restarts != 0 || row.Reason != "" {
		t.Errorf("expected zero state for empty pod, got restarts=%d reason=%q", row.Restarts, row.Reason)
	}
}
