package lifecycle

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHelmOutput(t *testing.T) {
	var b bytes.Buffer
	h := &helmOutput{to: &b}
	in := "Release \"authentik\" does not exist. Installing it now.\r\n" +
		"I0101 23:06:40.147567    5784 warnings.go:107] \"Warning: would violate PodSecurity\"\n" +
		"NAME: authentik\nSTATUS: deployed\nNOTES:\n1. Get your password by running:\n  kubectl get secret\n"
	for _, part := range strings.SplitAfter(in, "a") { // arrives in pieces
		if n, err := h.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatal(n, err)
		}
	}
	if _, err := h.Write([]byte("Error: context deadline exceeded")); err != nil {
		t.Fatal(err)
	}
	h.close()
	if want := "Release \"authentik\" does not exist. Installing it now.\nNAME: authentik\nSTATUS: deployed\nError: context deadline exceeded\n"; b.String() != want {
		t.Errorf("got\n%s", b.String())
	}
}

func TestBeatSaysWhatIsMissing(t *testing.T) {
	var b bytes.Buffer
	h, done := &helmOutput{to: &b}, make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		beat(h, done, time.Millisecond, func() string { return "authentik-server-1" })
	}()
	time.Sleep(30 * time.Millisecond)
	close(done)
	wg.Wait()
	if !strings.Contains(b.String(), "still starting after 0s: authentik-server-1\n") {
		t.Errorf("got %q", b.String())
	}
}

func TestNotReady(t *testing.T) {
	pod := func(name string, ready corev1.ConditionStatus, waiting string, restarts int32) corev1.Pod {
		p := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name}, Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: ready}}}}
		if waiting != "" {
			p.Status.ContainerStatuses = []corev1.ContainerStatus{{RestartCount: restarts, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: waiting}}}}
		}
		return p
	}
	job := pod("job", "False", "", 0)
	job.Status.Phase = corev1.PodSucceeded
	got := notReady([]corev1.Pod{pod("db", "True", "", 0), job, pod("server", "False", "CrashLoopBackOff", 4), pod("worker", "False", "ContainerCreating", 0)})
	if got != "server (CrashLoopBackOff, 4 restarts), worker" {
		t.Errorf("got %q", got)
	}
}
