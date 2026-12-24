package main

// lb_config_builders.go — migration shim: delegates to internal/cluster so
// that existing callers in the main package compile unchanged.

import "github.com/MarcelSchindel/proxkube/internal/cluster"

// buildHAProxyConfig generates the haproxy.cfg for the cluster LB VM.
func buildHAProxyConfig(cfg runtimeConfig) string { return cluster.HAProxyConfig(cfg) }

// buildKeepalivedConfig generates the keepalived.conf for the cluster LB VM.
func buildKeepalivedConfig(clusterName, vip string, primary bool, iface string, peers []string) string {
	return cluster.KeepalivedConfig(clusterName, vip, primary, iface, peers)
}
