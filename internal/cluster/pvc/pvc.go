// Package pvc gathers PersistentVolumeClaim data for the proxkube TUI.
package pvc

import (
	"context"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Row holds the display fields for a single PersistentVolumeClaim.
type Row struct {
	Namespace    string
	Name         string
	Status       string
	PVName       string
	StorageClass string
	Capacity     string
	AccessModes  string
	VolumeMode   string
}

// Data is the result returned by GatherPVCs.
type Data struct {
	Rows []Row
}

// Deps bundles the injectable dependencies needed by GatherPVCs.
type Deps struct {
	// NewK8sClient creates a Kubernetes clientset from the config.
	NewK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)
}

// GatherPVCs lists all PVCs across namespaces and returns sorted row data.
func GatherPVCs(cfg core.Config, deps *Deps) (Data, error) {
	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		return Data{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	list, err := client.CoreV1().PersistentVolumeClaims("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return Data{}, err
	}

	rows := make([]Row, 0, len(list.Items))
	for _, pvc := range list.Items {
		rows = append(rows, BuildRow(pvc))
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Namespace != rows[j].Namespace {
			return rows[i].Namespace < rows[j].Namespace
		}
		return rows[i].Name < rows[j].Name
	})
	return Data{Rows: rows}, nil
}

// BuildRow converts a single PVC object into a Row.
func BuildRow(pvc corev1.PersistentVolumeClaim) Row {
	return Row{
		Namespace:    pvc.Namespace,
		Name:         pvc.Name,
		Status:       string(pvc.Status.Phase),
		PVName:       pvc.Spec.VolumeName,
		StorageClass: StorageClass(pvc),
		Capacity:     Capacity(pvc),
		AccessModes:  AccessModes(pvc),
		VolumeMode:   VolumeMode(pvc),
	}
}

// Capacity returns the storage capacity string, preferring status over spec.
func Capacity(pvc corev1.PersistentVolumeClaim) string {
	if pvc.Status.Capacity != nil {
		if q, ok := pvc.Status.Capacity["storage"]; ok {
			return q.String()
		}
	}
	if pvc.Spec.Resources.Requests != nil {
		if q, ok := pvc.Spec.Resources.Requests["storage"]; ok {
			return q.String()
		}
	}
	return "—"
}

// StorageClass returns the storage class name or "—".
func StorageClass(pvc corev1.PersistentVolumeClaim) string {
	if pvc.Spec.StorageClassName != nil && *pvc.Spec.StorageClassName != "" {
		return *pvc.Spec.StorageClassName
	}
	return "—"
}

// AccessModes returns a compact comma-separated access-mode string.
func AccessModes(pvc corev1.PersistentVolumeClaim) string {
	modes := pvc.Status.AccessModes
	if len(modes) == 0 {
		modes = pvc.Spec.AccessModes
	}
	modeStrs := make([]string, 0, len(modes))
	for _, m := range modes {
		s := string(m)
		s = strings.ReplaceAll(s, "ReadWriteOnce", "RWO")
		s = strings.ReplaceAll(s, "ReadWriteMany", "RWX")
		s = strings.ReplaceAll(s, "ReadOnlyMany", "ROX")
		s = strings.ReplaceAll(s, "ReadWriteOncePod", "RWOP")
		modeStrs = append(modeStrs, s)
	}
	if len(modeStrs) > 0 {
		return strings.Join(modeStrs, ",")
	}
	return "—"
}

// VolumeMode returns the volume mode string or "—".
func VolumeMode(pvc corev1.PersistentVolumeClaim) string {
	if pvc.Spec.VolumeMode != nil {
		return string(*pvc.Spec.VolumeMode)
	}
	return "—"
}
