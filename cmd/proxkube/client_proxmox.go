package main

import (
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// ProxmoxClient is the Proxmox API client used by cmd/proxkube.
type ProxmoxClient = proxmox.Client

func newProxmoxClient(cfg core.Config) (proxmox.Client, error) {
	return proxmox.New(cfg)
}
