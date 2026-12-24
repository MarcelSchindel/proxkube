package install

import (
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
)

func TestClusterVMsStartAtBoot(t *testing.T) {
	p := BuildVMCloudInitParams(2, 2048, "host", "ip=dhcp", "ubuntu", "")
	if p["onboot"] != "1" {
		t.Fatalf("cluster VMs must start with their Proxmox host, got onboot=%q", p["onboot"])
	}
	if StartupOrder(cluster.RoleLB) != "order=1" || StartupOrder(cluster.RoleCP) != "order=2" || StartupOrder(cluster.RoleWorker) != "order=3" {
		t.Fatal("boot order must be load balancer, control plane, worker")
	}
}
