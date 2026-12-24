package main

import (
	"encoding/json"
	"strings"
)

type kubectlVersionPayload struct {
	ServerVersion struct {
		GitVersion string `json:"gitVersion"`
	} `json:"serverVersion"`
}

func clusterServerVersion(cfg runtimeConfig, cp1IP string) string {
	if v, err := k8sServerVersion(cfg); err == nil {
		return strings.TrimPrefix(strings.TrimSpace(v), "v")
	}
	raw, _ := vmSSH(cfg, cp1IP, "kubectl version -o json 2>/dev/null")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var v kubectlVersionPayload
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(v.ServerVersion.GitVersion), "v")
}
