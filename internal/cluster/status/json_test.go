package status

import (
	"encoding/json"
	"strings"
	"testing"
)

// The Desktop app reads `proxkube status --json`; these keys are its contract.
func TestDataJSONKeys(t *testing.T) {
	d := Data{
		ClusterName:  "homelab-ha",
		VMs:          []VMStatusRow{{VMID: 200, Name: "homelab-ha-cp-1", Status: "running", Node: "pve2"}},
		VMAPIok:      true,
		K8sReachable: true,
		Nodes:        []NodeStatusRow{{Name: "homelab-ha-cp-1", Ready: "Ready", Role: "control-plane", IP: "10.10.10.200", Version: "v1.37.1"}},
		Pods:         []PodStatusRow{{Name: "etcd-x", Ready: "1/1", Phase: "Running", Restarts: 2, Node: "homelab-ha-cp-1"}},
		NodeRes:      []NodeResRow{{Name: "homelab-ha-cp-1", CPU: "2 / 2", Mem: "1Gi / 3Gi", Pods: "12"}},
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, k := range []string{`"cluster":"homelab-ha"`, `"vmid":200`, `"node":"pve2"`, `"vm_api_ok":true`, `"k8s_reachable":true`,
		`"ready":"Ready"`, `"ip":"10.10.10.200"`, `"restarts":2`, `"node_resources":[`, `"cpu":"2 / 2"`} {
		if !strings.Contains(s, k) {
			t.Errorf("missing %s in %s", k, s)
		}
	}
}
