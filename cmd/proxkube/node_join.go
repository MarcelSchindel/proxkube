package main

import (
	"fmt"

	scalepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/scale"
)

// node_join.go — `proxkube node-join --host <ip> --user <user> --name <node>`:
// add a machine outside Proxmox (mini PC, Raspberry Pi with Ubuntu/Debian) as
// a worker. The machine needs proxkube's SSH public key and passwordless sudo.

func runNodeJoin(cfg runtimeConfig, args []string) error {
	n := scalepkg.ExternalNode{
		IP:   flagString(args, "--host"),
		User: flagString(args, "--user"),
		Name: flagString(args, "--name"),
		// --control-plane: join as extra etcd member (third vote for HA on two Proxmox hosts)
		ControlPlane: hasFlag(args, "--control-plane"),
	}
	if n.IP == "" || n.User == "" || n.Name == "" {
		return fmt.Errorf("usage: proxkube node-join --host <ip> --user <ssh-user> --name <node-name> [--control-plane]")
	}
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}
	return scalepkg.JoinExternalNode(cfg, newRealScaleDeps(cfg, pc), n, func(l string) { fmt.Println(l) })
}
