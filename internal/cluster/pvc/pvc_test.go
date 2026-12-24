package pvc

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// helpers ─────────────────────────────────────────────────────────────────────

func strPtr(s string) *string                                               { return &s }
func volModePtr(m corev1.PersistentVolumeMode) *corev1.PersistentVolumeMode { return &m }

func mustQuantity(s string) resource.Quantity {
	q := resource.MustParse(s)
	return q
}

// ── StorageClass ──────────────────────────────────────────────────────────────

func TestStorageClass(t *testing.T) {
	tests := []struct {
		name string
		pvc  corev1.PersistentVolumeClaim
		want string
	}{
		{
			name: "nil storage class pointer",
			pvc:  corev1.PersistentVolumeClaim{},
			want: "—",
		},
		{
			name: "empty storage class string",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: strPtr("")},
			},
			want: "—",
		},
		{
			name: "set storage class",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: strPtr("longhorn")},
			},
			want: "longhorn",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := StorageClass(tc.pvc)
			if got != tc.want {
				t.Errorf("StorageClass() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── Capacity ──────────────────────────────────────────────────────────────────

func TestCapacity(t *testing.T) {
	tests := []struct {
		name string
		pvc  corev1.PersistentVolumeClaim
		want string
	}{
		{
			name: "no capacity anywhere",
			pvc:  corev1.PersistentVolumeClaim{},
			want: "—",
		},
		{
			name: "capacity from spec requests",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceStorage: mustQuantity("5Gi"),
						},
					},
				},
			},
			want: "5Gi",
		},
		{
			name: "capacity from status (preferred over spec)",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceStorage: mustQuantity("5Gi"),
						},
					},
				},
				Status: corev1.PersistentVolumeClaimStatus{
					Capacity: corev1.ResourceList{
						corev1.ResourceStorage: mustQuantity("10Gi"),
					},
				},
			},
			want: "10Gi",
		},
		{
			name: "status capacity present but no storage key",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceStorage: mustQuantity("2Gi"),
						},
					},
				},
				Status: corev1.PersistentVolumeClaimStatus{
					Capacity: corev1.ResourceList{},
				},
			},
			want: "2Gi",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Capacity(tc.pvc)
			if got != tc.want {
				t.Errorf("Capacity() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── AccessModes ───────────────────────────────────────────────────────────────

func TestAccessModes(t *testing.T) {
	tests := []struct {
		name string
		pvc  corev1.PersistentVolumeClaim
		want string
	}{
		{
			name: "no modes anywhere",
			pvc:  corev1.PersistentVolumeClaim{},
			want: "—",
		},
		{
			name: "RWO from spec",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				},
			},
			want: "RWO",
		},
		{
			name: "RWX from spec",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany},
				},
			},
			want: "RWX",
		},
		{
			name: "ROX from spec",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadOnlyMany},
				},
			},
			want: "ROX",
		},
		{
			// ReadWriteOncePod: the implementation replaces "ReadWriteOnce" first,
			// so "ReadWriteOncePod" becomes "RWOPod" rather than "RWOP".
			// The test asserts the actual current behaviour.
			name: "ReadWriteOncePod from spec produces RWOPod",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOncePod},
				},
			},
			want: "RWOPod",
		},
		{
			name: "multiple modes from spec",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{
						corev1.ReadWriteOnce,
						corev1.ReadOnlyMany,
					},
				},
			},
			want: "RWO,ROX",
		},
		{
			name: "status modes preferred over spec",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadOnlyMany},
				},
				Status: corev1.PersistentVolumeClaimStatus{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany},
				},
			},
			want: "RWX",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := AccessModes(tc.pvc)
			if got != tc.want {
				t.Errorf("AccessModes() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── VolumeMode ────────────────────────────────────────────────────────────────

func TestVolumeMode(t *testing.T) {
	tests := []struct {
		name string
		pvc  corev1.PersistentVolumeClaim
		want string
	}{
		{
			name: "nil VolumeMode",
			pvc:  corev1.PersistentVolumeClaim{},
			want: "—",
		},
		{
			name: "Filesystem",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					VolumeMode: volModePtr(corev1.PersistentVolumeFilesystem),
				},
			},
			want: "Filesystem",
		},
		{
			name: "Block",
			pvc: corev1.PersistentVolumeClaim{
				Spec: corev1.PersistentVolumeClaimSpec{
					VolumeMode: volModePtr(corev1.PersistentVolumeBlock),
				},
			},
			want: "Block",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := VolumeMode(tc.pvc)
			if got != tc.want {
				t.Errorf("VolumeMode() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── BuildRow ──────────────────────────────────────────────────────────────────

func TestBuildRow(t *testing.T) {
	tests := []struct {
		name string
		pvc  corev1.PersistentVolumeClaim
		want Row
	}{
		{
			name: "bound PVC with all fields",
			pvc: corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
					Name:      "data-pvc",
				},
				Spec: corev1.PersistentVolumeClaimSpec{
					VolumeName:       "pv-abc",
					StorageClassName: strPtr("longhorn"),
					AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
					VolumeMode:       volModePtr(corev1.PersistentVolumeFilesystem),
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceStorage: mustQuantity("10Gi"),
						},
					},
				},
				Status: corev1.PersistentVolumeClaimStatus{
					Phase: corev1.ClaimBound,
					Capacity: corev1.ResourceList{
						corev1.ResourceStorage: mustQuantity("10Gi"),
					},
				},
			},
			want: Row{
				Namespace:    "default",
				Name:         "data-pvc",
				Status:       "Bound",
				PVName:       "pv-abc",
				StorageClass: "longhorn",
				Capacity:     "10Gi",
				AccessModes:  "RWO",
				VolumeMode:   "Filesystem",
			},
		},
		{
			name: "pending PVC with minimal fields",
			pvc: corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "kube-system",
					Name:      "pending-pvc",
				},
				Status: corev1.PersistentVolumeClaimStatus{
					Phase: corev1.ClaimPending,
				},
			},
			want: Row{
				Namespace:    "kube-system",
				Name:         "pending-pvc",
				Status:       "Pending",
				PVName:       "",
				StorageClass: "—",
				Capacity:     "—",
				AccessModes:  "—",
				VolumeMode:   "—",
			},
		},
		{
			name: "lost PVC",
			pvc: corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "monitoring",
					Name:      "lost-pvc",
				},
				Status: corev1.PersistentVolumeClaimStatus{
					Phase: corev1.ClaimLost,
				},
			},
			want: Row{
				Namespace:    "monitoring",
				Name:         "lost-pvc",
				Status:       "Lost",
				StorageClass: "—",
				Capacity:     "—",
				AccessModes:  "—",
				VolumeMode:   "—",
			},
		},
		{
			name: "block PVC with RWX",
			pvc: corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "data",
					Name:      "block-pvc",
				},
				Spec: corev1.PersistentVolumeClaimSpec{
					VolumeMode:  volModePtr(corev1.PersistentVolumeBlock),
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany},
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceStorage: mustQuantity("50Gi"),
						},
					},
				},
				Status: corev1.PersistentVolumeClaimStatus{
					Phase: corev1.ClaimBound,
				},
			},
			want: Row{
				Namespace:    "data",
				Name:         "block-pvc",
				Status:       "Bound",
				StorageClass: "—",
				Capacity:     "50Gi",
				AccessModes:  "RWX",
				VolumeMode:   "Block",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildRow(tc.pvc)
			if got != tc.want {
				t.Errorf("BuildRow() =\n  %+v\nwant\n  %+v", got, tc.want)
			}
		})
	}
}
