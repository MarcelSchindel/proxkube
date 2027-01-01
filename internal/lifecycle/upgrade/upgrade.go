// Package upgrade manages Kubernetes version upgrades and OS rolling upgrades
// for proxkube-managed clusters.
package upgrade

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
)

// NodeInfo describes one cluster node for upgrade purposes.
// UserLabel keeps the SSH user of a machine that was added with node-join.
const UserLabel = "proxkube.io/ssh-user"

type NodeInfo struct {
	Name    string
	IP      string
	Role    string // "control-plane" | "worker" | "master"
	Version string
	VMID    int
	// External is a machine that was added with node-join; User is who logs in there.
	External bool
	User     string
}

// Data holds upgrade state for the whole cluster.
type Data struct {
	CurrentVersion string
	LatestVersion  string
	Nodes          []NodeInfo
}

// GatherData queries the k8s API for current node versions and fetches the
// latest stable Kubernetes release from upstream.
func GatherData(cfg core.Config) (Data, error) {
	cs, err := core.NewK8sClient(cfg)
	if err != nil {
		return Data{}, fmt.Errorf("k8s client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	nodeList, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return Data{}, fmt.Errorf("list nodes: %w", err)
	}

	var data Data
	for _, n := range nodeList.Items {
		data.CurrentVersion = n.Status.NodeInfo.KubeletVersion
		data.Nodes = append(data.Nodes, NodeInfo{
			Name:     n.Name,
			IP:       k8shelpers.NodeInternalIP(n),
			Role:     k8shelpers.NodeRole(n),
			Version:  n.Status.NodeInfo.KubeletVersion,
			External: n.Labels["proxkube.io/external"] == "true", User: n.Labels[UserLabel],
		})
	}
	data.LatestVersion = FetchLatestK8sVersion()
	return data, nil
}

// FetchLatestK8sVersion fetches the latest stable Kubernetes version string
// from the upstream distribution endpoint.
func FetchLatestK8sVersion() string { return fetchVersion("stable") }

// fetchVersion reads a release channel such as "stable" or "stable-1.38"; ""
// when it does not exist (yet) or cannot be reached.
func fetchVersion(channel string) string {
	hc := &http.Client{Timeout: 5 * time.Second}
	resp, err := hc.Get("https://dl.k8s.io/release/" + channel + ".txt")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// GatherOSUpgradeNodes lists all cluster nodes with their roles and Proxmox VMIDs.
func GatherOSUpgradeNodes(cfg core.Config) ([]NodeInfo, error) {
	cs, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("k8s client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	nodeList, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}

	cpPrefix := cluster.VMPrefixCP(cfg.ClusterName)
	workerPrefix := cluster.VMPrefixWorker(cfg.ClusterName)

	var nodes []NodeInfo
	for _, n := range nodeList.Items {
		nodes = append(nodes, NodeInfo{
			Name: n.Name,
			IP:   k8shelpers.NodeInternalIP(n),
			Role: k8shelpers.NodeRole(n),
			VMID: nodeVMID(n.Name, cpPrefix, workerPrefix, cfg),
		})
	}

	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Role != nodes[j].Role {
			return nodes[i].Role == "control-plane"
		}
		return nodes[i].Name < nodes[j].Name
	})
	return nodes, nil
}

func nodeVMID(name, cpPrefix, workerPrefix string, cfg core.Config) int {
	if strings.HasPrefix(name, cpPrefix) {
		var idx int
		if _, e := fmt.Sscanf(strings.TrimPrefix(name, cpPrefix), "%d", &idx); e == nil && idx >= 1 {
			return cfg.CPVMIDStart + idx - 1
		}
	} else if strings.HasPrefix(name, workerPrefix) {
		var idx int
		if _, e := fmt.Sscanf(strings.TrimPrefix(name, workerPrefix), "%d", &idx); e == nil && idx >= 1 {
			return cfg.WorkerVMIDStart + idx - 1
		}
	}
	return 0
}
