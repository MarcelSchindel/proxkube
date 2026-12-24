package proxmox

import (
	"context"
	"strings"
)

// PlacedVM is a VM together with the Proxmox node it lives on.
type PlacedVM struct {
	VMStatus
	Node string
}

// SearchNodes returns the nodes to look at: primary first, then the extra
// comma-separated nodes (PROXMOX_NODES / placement lists) and every online
// node the API reports – so VMs are found even after a manual migration.
func SearchNodes(ctx context.Context, pc Client, primary string, extra ...string) []string {
	out := make([]string, 0, 4)
	out = addNode(out, primary)
	for _, e := range extra {
		for _, n := range strings.Split(e, ",") {
			out = addNode(out, n)
		}
	}
	if pc == nil {
		return out
	}
	if nodes, err := pc.ListNodes(ctx); err == nil {
		for _, n := range nodes {
			if n.Status == "" || n.Status == "online" {
				out = addNode(out, n.Node)
			}
		}
	}
	return out
}

func addNode(list []string, n string) []string {
	n = strings.TrimSpace(n)
	if n == "" {
		return list
	}
	for _, have := range list {
		if have == n {
			return list
		}
	}
	return append(list, n)
}

// ListAllVMs lists the QEMU VMs of all given nodes. Unreachable nodes are
// skipped; the error is only returned when no node answered.
func ListAllVMs(ctx context.Context, pc Client, nodes []string) ([]PlacedVM, error) {
	var out []PlacedVM
	var firstErr error
	ok := false
	for _, n := range nodes {
		vms, err := pc.ListQemuVMs(ctx, n)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		ok = true
		for _, v := range vms {
			out = append(out, PlacedVM{VMStatus: v, Node: n})
		}
	}
	if !ok && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// NodeOf returns the node of vmid in vms, or fallback when it is not listed.
func NodeOf(vms []PlacedVM, vmid int, fallback string) string {
	for _, v := range vms {
		if v.VMID == vmid {
			return v.Node
		}
	}
	return fallback
}
