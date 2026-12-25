package hetzner

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

const machineOutput = `cpu=Intel(R) Core(TM) i7-7700 CPU @ 3.60GHz
threads=8
ram=63
os=Debian GNU/Linux 13 (trixie)
kernel=7.0.14-36-pve
pve=9.2.1
uptime=600
disks={"blockdevices":[{"name":"sda","size":250059350016,"rota":false,"rm":false,"type":"disk","tran":"sata","model":"Samsung SSD 850 "},{"name":"sdb","size":4000787030016,"rota":true,"rm":false,"type":"disk","tran":"sata","model":"HDD X"},{"name":"nvme0n1","size":512110190592,"rota":false,"rm":false,"type":"disk","tran":"nvme","model":null},{"name":"zd0","size":0,"rota":false,"rm":false,"type":"disk","tran":null,"model":null}]}
raid=md0 raid1 0 idle
raid=md1 raid1 1 recover
nic=enp0s31f6|1000|Ethernet Connection (2) I219-LM
bridge=vmbr1
addr=[{"ifname":"lo","operstate":"UNKNOWN","address":"00:00:00:00:00:00","addr_info":[{"local":"127.0.0.1","prefixlen":8,"scope":"host"}]},{"ifname":"enp0s31f6","operstate":"UP","address":"aa:bb:cc:dd:ee:ff","addr_info":[{"local":"192.0.2.7","prefixlen":26,"scope":"global"},{"local":"fe80::1","prefixlen":64,"scope":"link"}]},{"ifname":"vmbr1","operstate":"UNKNOWN","address":"12:34:56:78:9a:bc","addr_info":[{"local":"10.10.10.1","prefixlen":24,"scope":"global"}]}]
`

func TestParseMachine(t *testing.T) {
	m, err := parseMachine(machineOutput)
	if err != nil {
		t.Fatal(err)
	}
	if m.Threads != 8 || m.RAMGB != 63 || m.Proxmox != "9.2.1" || len(m.Disks) != 3 || len(m.RAID) != 2 || len(m.NICs) != 2 {
		t.Fatalf("machine = %+v", m)
	}
	if m.Disks[0].Kind != "SSD" || m.Disks[0].Model != "Samsung SSD 850" || m.Disks[1].Kind != "HDD" || m.Disks[2].Kind != "NVMe" {
		t.Errorf("disks = %+v", m.Disks)
	}
	if !m.RAID[0].Healthy || m.RAID[1].Healthy || !m.RAID[1].Syncing {
		t.Errorf("raid = %+v", m.RAID)
	}
	if n := m.NICs[0]; !n.Up || n.Mbit != 1000 || n.MAC != "aa:bb:cc:dd:ee:ff" || strings.Join(n.Addresses, " ") != "192.0.2.7/26" || !strings.Contains(n.Model, "I219") {
		t.Errorf("nic = %+v", n)
	}
	if n := m.NICs[1]; !n.Bridge || !n.Up || n.Addresses[0] != "10.10.10.1/24" {
		t.Errorf("bridge = %+v", n)
	}
}

// The script itself, on whatever machine runs the tests.
func TestDetailsScriptRuns(t *testing.T) {
	for _, tool := range []string{"bash", "ip", "lsblk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("needs " + tool)
		}
	}
	cmd := exec.Command("bash", "-s")
	cmd.Stdin = strings.NewReader(detailsScript)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if m, err := parseMachine(string(out)); err != nil || m.OS == "" || m.RAMGB == 0 {
		t.Errorf("%+v, %v\n%s", m, err, out)
	}
}

type silent struct{ fakeServer }

func (silent) Run(context.Context, string, string) (string, error) {
	return "", errors.New("timeout")
}

func TestDetailsWithoutAnswer(t *testing.T) {
	_, o := startRobot(t)
	for name, r := range map[string]Remote{"unknown host key": nil, "no answer": &silent{}} {
		d, err := o.Client.Details(context.Background(), 7, r)
		if err != nil || d.Machine != nil || d.Problem == "" || len(d.IPv4) != 1 || d.IPv4[0] != "192.0.2.7" {
			t.Errorf("%s: %+v, %v", name, d, err)
		}
	}
}
