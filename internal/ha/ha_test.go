package ha

import (
	"strings"
	"testing"
)

const discoveryOut = `@@status
[{"id":"cluster","name":"homelab","nodes":2,"quorate":1,"type":"cluster","version":2},
 {"id":"node/pve1","ip":"192.168.1.10","local":1,"name":"pve1","nodeid":1,"online":1,"type":"node"},
 {"id":"node/pve2","ip":"192.168.1.11","local":0,"name":"pve2","nodeid":2,"online":1,"type":"node"}]

@@nodes
[{"node":"pve1","status":"online","maxmem":17179869184,"mem":4294967296,"maxcpu":8},
 {"node":"pve2","status":"online","maxmem":17179869184,"mem":2147483648,"maxcpu":4}]

@@quorum
Cluster information
-------------------
Name:             homelab

Quorum information
------------------
Quorate:          Yes

Votequorum information
----------------------
Expected votes:   3
Highest expected: 3
Total votes:      3
Quorum:           2
Flags:            Quorate Qdevice

Membership information
----------------------
    Nodeid      Votes    Qdevice Name
0x00000001          1    A,V,NMW 192.168.1.10 (local)
0x00000002          1    A,V,NMW 192.168.1.11
0x00000000          1            Qdevice

@@storage
[{"storage":"local","type":"dir","content":"iso,vztmpl,backup"},
 {"storage":"local-lvm","type":"lvmthin","content":"images,rootdir"},
 {"storage":"nas","type":"nfs","content":"images,backup","shared":1},
 {"storage":"old","type":"dir","content":"images","disable":1}]

@@guests
[{"vmid":101,"name":"homeassistant","node":"pve1","type":"qemu","status":"running","maxmem":2147483648},
 {"vmid":9000,"name":"ubuntu-noble-template","node":"pve1","type":"qemu","status":"stopped","template":1},
 {"vmid":105,"name":"nginx","node":"pve2","type":"lxc","status":"running","maxmem":536870912}]
`

func TestParseDiscovery(t *testing.T) {
	d, err := ParseDiscovery(discoveryOut)
	if err != nil {
		t.Fatal(err)
	}
	if d.Cluster != "homelab" || len(d.Nodes) != 2 {
		t.Fatalf("cluster/nodes: %+v", d)
	}
	if n := d.Nodes[0]; n.Name != "pve1" || n.IP != "192.168.1.10" || !n.Local || n.CPUs != 8 || n.MemFreeMiB() != 12288 {
		t.Errorf("pve1: %+v (free %d)", n, n.MemFreeMiB())
	}
	if !d.Quorum.Quorate || d.Quorum.Expected != 3 || d.Quorum.Total != 3 || !d.Quorum.QDevice {
		t.Errorf("quorum: %+v", d.Quorum)
	}
	if len(d.Storages) != 2 || d.Storages[0].Name != "local-lvm" || d.Storages[0].Shared || !d.Storages[1].Shared {
		t.Errorf("storages: %+v", d.Storages)
	}
	if len(d.Guests) != 3 || !d.Guests[2].Template || d.Guests[1].Type != "lxc" {
		t.Errorf("guests: %+v", d.Guests)
	}
}

func TestParseDiscoveryStandalone(t *testing.T) {
	out := "@@status\n[{\"id\":\"node/pve\",\"name\":\"pve\",\"online\":1,\"local\":1,\"type\":\"node\"}]\n@@nodes\n[{\"node\":\"pve\",\"status\":\"online\",\"maxmem\":8589934592,\"mem\":6442450944,\"maxcpu\":4}]\n@@quorum\n\n@@storage\n[]\n@@guests\n[]\n"
	d, err := ParseDiscovery(out)
	if err != nil {
		t.Fatal(err)
	}
	if d.Cluster != "" || !d.Quorum.Quorate || d.Quorum.Total != 1 || len(d.Nodes) != 1 {
		t.Errorf("standalone: %+v", d)
	}
}

func analyze(members []Member, votes []string, qdevice bool) Report {
	return Analyze(Input{Members: members, PVEVotes: votes, QDevice: qdevice, LBEnabled: true})
}

func TestTwoHostsWithoutWitnessIsNotHA(t *testing.T) {
	d, _ := ParseDiscovery(discoveryOut)
	p := Place(d, PlanOptions{Workers: 2, CPMemMiB: 3072, WorkerMemMiB: 4096, LBMemMiB: 512, LBCount: 2})
	if len(p.CPNodes) != 3 || len(p.LBNodes) != 2 || p.LBNodes[0] == p.LBNodes[1] {
		t.Fatalf("placement: %+v", p)
	}
	rep := analyze(Members("k8s", p, nil, 3072, 4096, 512), []string{"pve1", "pve2"}, false)
	if rep.Tolerates {
		t.Fatalf("2 hosts, 3 CPs (2+1) must not tolerate a host failure: %+v", rep)
	}
	down := 0
	for _, imp := range rep.Impacts {
		if imp.Verdict == "down" {
			down++
			if imp.EtcdLeft != 1 || imp.EtcdTotal != 3 {
				t.Errorf("down host should leave 1/3 etcd: %+v", imp)
			}
		}
	}
	if down != 1 {
		t.Errorf("exactly the host with 2 CPs is fatal, got %d: %+v", down, rep.Impacts)
	}
	if !strings.Contains(strings.Join(rep.Advice, " "), "QDevice") || !strings.Contains(strings.Join(rep.Advice, " "), "dritten Rechner") {
		t.Errorf("advice should name QDevice and a third machine: %v", rep.Advice)
	}
}

func TestTwoHostsPlusPiIsHA(t *testing.T) {
	d, _ := ParseDiscovery(discoveryOut)
	p := Place(d, PlanOptions{ExternalCPs: 1, Workers: 2, CPMemMiB: 3072, WorkerMemMiB: 4096, LBMemMiB: 512, LBCount: 2})
	if len(p.CPNodes) != 2 || p.CPNodes[0] == p.CPNodes[1] {
		t.Fatalf("2 proxmox CPs on different hosts expected: %+v", p.CPNodes)
	}
	if p.WorkerNodes[0] == p.WorkerNodes[1] {
		t.Errorf("workers should be spread: %v", p.WorkerNodes)
	}
	m := Members("k8s", p, []string{"192.168.1.50"}, 3072, 4096, 512)
	rep := analyze(m, []string{"pve1", "pve2"}, true)
	if !rep.Tolerates {
		t.Fatalf("2 hosts + Pi + QDevice should tolerate any single failure: %+v", rep)
	}
	for _, imp := range rep.Impacts {
		if !imp.APIOK || !imp.PVEQuorumOK {
			t.Errorf("%s: %+v", imp.Host, imp)
		}
	}
}

func TestSingleLBIsSinglePointOfFailure(t *testing.T) {
	m := make([]Member, 0, 7)
	m = append(m,
		Member{Name: "k-lb", Role: RoleLB, Host: "a"},
		Member{Name: "k-cp-1", Role: RoleCP, Host: "a"}, Member{Name: "k-cp-2", Role: RoleCP, Host: "b"}, Member{Name: "k-cp-3", Role: RoleCP, Host: "c"},
		Member{Name: "k-worker-1", Role: RoleWorker, Host: "b"}, Member{Name: "k-worker-2", Role: RoleWorker, Host: "c"},
	)
	rep := analyze(m, []string{"a", "b", "c"}, false)
	if rep.Tolerates {
		t.Fatal("one LB on host a must make host a fatal")
	}
	m = append(m, Member{Name: "k-lb-2", Role: RoleLB, Host: "b"})
	if rep = analyze(m, []string{"a", "b", "c"}, false); !rep.Tolerates {
		t.Fatalf("LB pair on 3 hosts should be HA: %+v", rep.Impacts)
	}
}

func TestSingleNodeCluster(t *testing.T) {
	rep := Analyze(Input{Members: []Member{{Name: "k-cp-1", Role: RoleCP, Host: "pve"}}, PVEVotes: []string{"pve"}, CPSchedulable: true})
	if rep.Tolerates || rep.Impacts[0].Verdict != "down" {
		t.Errorf("single node: %+v", rep)
	}
}

func TestLocalStorageDegrades(t *testing.T) {
	m := make([]Member, 0, 7)
	m = append(m,
		Member{Name: "k-lb", Role: RoleLB, Host: "a"}, Member{Name: "k-lb-2", Role: RoleLB, Host: "b"},
		Member{Name: "k-cp-1", Role: RoleCP, Host: "a"}, Member{Name: "k-cp-2", Role: RoleCP, Host: "b"}, Member{Name: "k-cp-3", Role: RoleCP, Host: "c"},
		Member{Name: "k-worker-1", Role: RoleWorker, Host: "a"}, Member{Name: "k-worker-2", Role: RoleWorker, Host: "b"},
	)
	rep := Analyze(Input{Members: m, PVEVotes: []string{"a", "b", "c"}, LBEnabled: true, LocalStorage: true})
	if !rep.Tolerates {
		t.Fatal("local storage degrades but does not make it fatal")
	}
	if rep.Impacts[0].Verdict != "degraded" {
		t.Errorf("host a with a worker should be degraded: %+v", rep.Impacts[0])
	}
}

func TestPlaceReportsMemoryShortage(t *testing.T) {
	d := Discovery{Nodes: []PVENode{{Name: "pve", Online: true, MemTotal: 8 << 30, MemUsed: 6 << 30}}}
	p := Place(d, PlanOptions{Workers: 1, CPMemMiB: 2048, WorkerMemMiB: 2048, LBMemMiB: 512, LBCount: 2})
	joined := strings.Join(p.Problems, " ")
	if !strings.Contains(joined, "frei nur") || !strings.Contains(joined, "Nur ein Proxmox-Host") {
		t.Errorf("problems: %v", p.Problems)
	}
}
