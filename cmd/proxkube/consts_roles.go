package main

// consts_roles.go — migration shim: re-exports from internal/cluster so that
// all existing callers in the main package continue to compile unchanged.

import "github.com/MarcelSchindel/proxkube/internal/cluster"

// NodeRole is an alias for cluster.NodeRole.
type NodeRole = cluster.NodeRole

const (
	RoleCP     = cluster.RoleCP
	RoleWorker = cluster.RoleWorker
	RoleLB     = cluster.RoleLB
)
