package ready

import (
	"context"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestWorkloads(t *testing.T) {
	two, zero := int32(2), int32(0)
	meta := func(n string) metav1.ObjectMeta { return metav1.ObjectMeta{Namespace: "x", Name: n} }
	c := fake.NewClientset(
		&appsv1.Deployment{ObjectMeta: meta("ok"), Status: appsv1.DeploymentStatus{ReadyReplicas: 1}},
		&appsv1.Deployment{ObjectMeta: meta("half"), Spec: appsv1.DeploymentSpec{Replicas: &two}, Status: appsv1.DeploymentStatus{ReadyReplicas: 1}},
		&appsv1.Deployment{ObjectMeta: meta("off"), Spec: appsv1.DeploymentSpec{Replicas: &zero}},
		&appsv1.StatefulSet{ObjectMeta: meta("db")},
		&appsv1.DaemonSet{ObjectMeta: meta("agent"), Status: appsv1.DaemonSetStatus{DesiredNumberScheduled: 3, NumberReady: 2}},
	)
	got, err := Workloads(context.Background(), c)
	if err != nil || strings.Join(got, " ") != "x/half x/db x/agent" {
		t.Errorf("%v %v", got, err)
	}
}

func TestVolumes(t *testing.T) {
	out := "pvc-1 attached healthy apps vault\npvc-2 attached degraded apps paperless\npvc-3 detached unknown old gone\npvc-4 attaching unknown <none> <none>\npvc-5 detached faulted apps broken\n"
	run := func(args ...string) (string, error) {
		if args[0] == "get" {
			return "customresourcedefinition/volumes.longhorn.io", nil
		}
		return out, nil
	}
	vols, err := Volumes(run)
	if err != nil || len(vols) != 4 || strings.Join(Incomplete(vols), " ") != "apps/paperless pvc-4 apps/broken" {
		t.Errorf("%+v %v", vols, err)
	}
	if vols, err := Volumes(func(...string) (string, error) { return "", nil }); err != nil || vols != nil {
		t.Errorf("without Longhorn: %v %v", vols, err)
	}
}

func TestSilent(t *testing.T) {
	now := time.Now()
	seen := map[string]time.Time{"a": now, "b": now.Add(-40 * time.Second)}
	if Silent("a", seen) || !Silent("b", seen) || !Silent("new", seen) {
		t.Error("wrong node is silent")
	}
}
