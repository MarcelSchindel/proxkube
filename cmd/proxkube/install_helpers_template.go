package main

// install_helpers_template.go — shim: all template lifecycle logic now lives in
// internal/install/template/template.go. Local wrappers keep existing callers
// in cmd/proxkube compiling unchanged.

import (
	tmplpkg "github.com/MarcelSchindel/proxkube/internal/install/template"
)

func newTemplateDeps(cfg runtimeConfig) tmplpkg.Deps {
	return tmplpkg.Deps{
		PveSSH:                 pveSSH,
		Eventf:                 installEventf,
		LatestStableK8sVersion: latestStableKubernetesVersion,
	}
}

func createTemplateOnProxmox(cfg runtimeConfig) error {
	return tmplpkg.CreateTemplateOnProxmox(newTemplateDeps(cfg), cfg)
}

func parseSSHPollOutput(combined string) (logLines []string, status string) {
	return tmplpkg.ParseSSHPollOutput(combined)
}

func setVMSSHKeyOnNode(pve PVERunner, cfg runtimeConfig, node string, vmid int, pubKey string) error {
	return tmplpkg.SetVMSSHKeyOnNode(pve, cfg.ProxmoxNode, node, vmid, pubKey)
}

func verifyVMCloudInitAccess(cfg runtimeConfig, node string, vmid int, expectedUser string) error {
	return tmplpkg.VerifyVMCloudInitAccess(newTemplateDeps(cfg), cfg, node, vmid, expectedUser)
}
