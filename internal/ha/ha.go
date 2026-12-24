// Package ha plans and checks highly available clusters spread over several
// Proxmox hosts: discovery of the Proxmox cluster (nodes, quorum, storage,
// guests), placement of control planes / workers / load balancers, and a
// failure-domain analysis – "what happens when host X fails?".
package ha

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// PVENode is one Proxmox node.
type PVENode struct {
	Name     string `json:"name"`
	IP       string `json:"ip,omitempty"`
	Online   bool   `json:"online"`
	Local    bool   `json:"local,omitempty"` // the node proxkube talks to (PROXMOX_HOST)
	MemTotal int64  `json:"memTotal"`        // bytes
	MemUsed  int64  `json:"memUsed"`         // bytes
	CPUs     int    `json:"cpus"`
}

// MemFreeMiB is the RAM still free on the node (running guests included).
func (n PVENode) MemFreeMiB() int64 { return (n.MemTotal - n.MemUsed) / (1024 * 1024) }

// Quorum is the corosync vote situation of the Proxmox cluster.
type Quorum struct {
	Quorate  bool `json:"quorate"`
	Expected int  `json:"expected"`
	Total    int  `json:"total"`
	QDevice  bool `json:"qdevice"`
}

// Storage is a Proxmox storage that can hold VM disks.
type Storage struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Shared bool     `json:"shared"`
	Nodes  []string `json:"nodes,omitempty"` // empty = all nodes
}

// Guest is a VM or container on the Proxmox cluster.
type Guest struct {
	VMID     int    `json:"vmid"`
	Name     string `json:"name"`
	Node     string `json:"node"`
	Type     string `json:"type"` // qemu | lxc
	Status   string `json:"status"`
	MaxMem   int64  `json:"maxmem"`
	Template bool   `json:"template,omitempty"`
}

// Discovery is everything the wizard needs to know about the Proxmox side.
type Discovery struct {
	Nodes    []PVENode `json:"nodes"`
	Quorum   Quorum    `json:"quorum"`
	Storages []Storage `json:"storages"`
	Guests   []Guest   `json:"guests"`
	Cluster  string    `json:"cluster,omitempty"` // Proxmox cluster name ("" = standalone node)
}

// ── parsing of pvesh / pvecm output ──────────────────────────────────────────

func jsonStart(out string) string {
	if i := strings.IndexAny(out, "[{"); i >= 0 {
		return out[i:]
	}
	return out
}

// ParseClusterStatus reads `pvesh get /cluster/status --output-format json`.
func ParseClusterStatus(out string) (clusterName string, nodes []PVENode, err error) {
	var items []struct {
		Type   string `json:"type"`
		Name   string `json:"name"`
		IP     string `json:"ip"`
		Online int    `json:"online"`
		Local  int    `json:"local"`
	}
	if err := json.Unmarshal([]byte(jsonStart(out)), &items); err != nil {
		return "", nil, fmt.Errorf("cluster status: %w", err)
	}
	for _, it := range items {
		switch it.Type {
		case "cluster":
			clusterName = it.Name
		case "node":
			nodes = append(nodes, PVENode{Name: it.Name, IP: it.IP, Online: it.Online == 1, Local: it.Local == 1})
		}
	}
	return clusterName, nodes, nil
}

// ParseNodeResources merges `pvesh get /nodes --output-format json` (memory,
// cpus, status) into nodes; nodes only known here are appended.
func ParseNodeResources(out string, nodes []PVENode) ([]PVENode, error) {
	var items []struct {
		Node   string `json:"node"`
		Status string `json:"status"`
		MaxMem int64  `json:"maxmem"`
		Mem    int64  `json:"mem"`
		MaxCPU int    `json:"maxcpu"`
	}
	if err := json.Unmarshal([]byte(jsonStart(out)), &items); err != nil {
		return nodes, fmt.Errorf("nodes: %w", err)
	}
	for _, it := range items {
		found := false
		for i := range nodes {
			if nodes[i].Name == it.Node {
				nodes[i].MemTotal, nodes[i].MemUsed, nodes[i].CPUs = it.MaxMem, it.Mem, it.MaxCPU
				nodes[i].Online = nodes[i].Online || it.Status == "online"
				found = true
			}
		}
		if !found {
			nodes = append(nodes, PVENode{Name: it.Node, Online: it.Status == "online", MemTotal: it.MaxMem, MemUsed: it.Mem, CPUs: it.MaxCPU})
		}
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
	return nodes, nil
}

// ParsePvecmStatus reads `pvecm status` (votequorum section).
func ParsePvecmStatus(out string) Quorum {
	var q Quorum
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch {
		case k == "Quorate":
			q.Quorate = strings.HasPrefix(strings.ToLower(v), "yes")
		case k == "Expected votes":
			q.Expected, _ = strconv.Atoi(firstField(v))
		case k == "Total votes":
			q.Total, _ = strconv.Atoi(firstField(v))
		case strings.HasPrefix(k, "Flags"):
			q.QDevice = q.QDevice || strings.Contains(v, "Qdevice")
		}
		if strings.Contains(l, "Qdevice") && strings.Contains(l, "A,V") {
			q.QDevice = true
		}
	}
	return q
}

func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

// ParseStorages reads `pvesh get /storage --output-format json`, keeping
// storages that can hold VM disks.
func ParseStorages(out string) ([]Storage, error) {
	var items []struct {
		Storage string `json:"storage"`
		Type    string `json:"type"`
		Content string `json:"content"`
		Shared  int    `json:"shared"`
		Nodes   string `json:"nodes"`
		Disable int    `json:"disable"`
	}
	if err := json.Unmarshal([]byte(jsonStart(out)), &items); err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}
	var res []Storage
	for _, it := range items {
		if it.Disable == 1 || !strings.Contains(it.Content, "images") {
			continue
		}
		st := Storage{Name: it.Storage, Type: it.Type, Shared: it.Shared == 1 || sharedType(it.Type)}
		for _, n := range strings.Split(it.Nodes, ",") {
			if n = strings.TrimSpace(n); n != "" {
				st.Nodes = append(st.Nodes, n)
			}
		}
		res = append(res, st)
	}
	return res, nil
}

// sharedType: storage types that are always shared between nodes.
func sharedType(t string) bool {
	switch t {
	case "rbd", "cephfs", "nfs", "cifs", "glusterfs", "iscsi", "iscsidirect", "pbs":
		return true
	}
	return false
}

// ParseGuests reads `pvesh get /cluster/resources --type vm --output-format json`.
func ParseGuests(out string) ([]Guest, error) {
	var items []struct {
		VMID     int    `json:"vmid"`
		Name     string `json:"name"`
		Node     string `json:"node"`
		Type     string `json:"type"`
		Status   string `json:"status"`
		MaxMem   int64  `json:"maxmem"`
		Template int    `json:"template"`
	}
	if err := json.Unmarshal([]byte(jsonStart(out)), &items); err != nil {
		return nil, fmt.Errorf("guests: %w", err)
	}
	res := make([]Guest, 0, len(items))
	for _, it := range items {
		res = append(res, Guest{VMID: it.VMID, Name: it.Name, Node: it.Node, Type: it.Type, Status: it.Status, MaxMem: it.MaxMem, Template: it.Template == 1})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].VMID < res[j].VMID })
	return res, nil
}

// DiscoveryScript is the one SSH command that collects all of the above.
const DiscoveryScript = "echo @@status; pvesh get /cluster/status --output-format json 2>/dev/null; " +
	"echo; echo @@nodes; pvesh get /nodes --output-format json 2>/dev/null; " +
	"echo; echo @@quorum; pvecm status 2>/dev/null; " +
	"echo; echo @@storage; pvesh get /storage --output-format json 2>/dev/null; " +
	"echo; echo @@guests; pvesh get /cluster/resources --type vm --output-format json 2>/dev/null; echo"

// ParseDiscovery splits the output of DiscoveryScript and parses each part.
func ParseDiscovery(out string) (Discovery, error) {
	parts := map[string]string{}
	cur := ""
	var b strings.Builder
	flush := func() {
		if cur != "" {
			parts[cur] = b.String()
		}
		b.Reset()
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "@@") {
			flush()
			cur = strings.TrimPrefix(strings.TrimSpace(l), "@@")
			continue
		}
		b.WriteString(l + "\n")
	}
	flush()
	var d Discovery
	var err error
	if strings.TrimSpace(parts["status"]) != "" {
		if d.Cluster, d.Nodes, err = ParseClusterStatus(parts["status"]); err != nil {
			return d, err
		}
	}
	if d.Nodes, err = ParseNodeResources(parts["nodes"], d.Nodes); err != nil {
		return d, err
	}
	d.Quorum = ParsePvecmStatus(parts["quorum"])
	if d.Cluster == "" {
		// standalone node: one vote, always quorate
		d.Quorum = Quorum{Quorate: true, Expected: 1, Total: 1}
	}
	if d.Storages, err = ParseStorages(parts["storage"]); err != nil {
		return d, err
	}
	if d.Guests, err = ParseGuests(parts["guests"]); err != nil {
		return d, err
	}
	return d, nil
}
