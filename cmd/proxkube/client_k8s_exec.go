package main

import (
	"io"

	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
)

// Migration shims — delegates to internal/k8s. Callers will be updated to
// import internal/k8s directly; these wrappers will be removed afterward.

func execInPod(cfg runtimeConfig, ns, pod, container string, argv []string, stdin io.Reader) (string, string, error) {
	return k8shelpers.ExecInPod(cfg, ns, pod, container, argv, stdin)
}

func execInFirstPod(cfg runtimeConfig, ns, selector string, argv []string, stdin io.Reader) (string, string, error) {
	return k8shelpers.ExecInFirstPod(cfg, ns, selector, argv, stdin)
}
