package main

// pvc.go — shim: PVC data types and gathering logic live in internal/cluster/pvc.
// pvcRow and pvcData are type aliases so pvc_ui.go compiles without modification.

import (
	pvcpkg "github.com/MarcelSchindel/proxkube/internal/cluster/pvc"
)

// pvcData is a type alias for the internal Data type.
type pvcData = pvcpkg.Data

// gatherPVCs delegates to the internal package.
func gatherPVCs(cfg runtimeConfig) (pvcData, error) {
	return pvcpkg.GatherPVCs(cfg, &pvcpkg.Deps{NewK8sClient: newKubernetesClient})
}
