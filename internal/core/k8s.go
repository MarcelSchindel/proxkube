package core

import (
	"fmt"
	"path/filepath"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// NewK8sClient builds a Kubernetes clientset from the kubeconfig referenced by
// cfg.KubeconfigPath.  Wraps clientcmd.BuildConfigFromFlags with a clearer
// error message.
func NewK8sClient(cfg Config) (*kubernetes.Clientset, error) {
	kubeconfig := filepath.Clean(cfg.KubeconfigPath)
	restCfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig %s: %w", kubeconfig, err)
	}
	// the default of 5 requests a second makes every page wait
	restCfg.QPS, restCfg.Burst = 50, 100
	return kubernetes.NewForConfig(restCfg)
}
