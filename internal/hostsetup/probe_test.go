package hostsetup

import (
	"errors"
	"strings"
	"testing"
)

const sample = `node=pve
memtotal=32800000
memavail=20971520
cores=8
bridge=192.168.1.10/24
gateway=192.168.1.1
storage=local,dir,90000000
storage=local-lvm,lvmthin,50000000
vm=100,nas,running,4096
vm=200,old,stopped,2048
vm=101,dns,running,0
neigh=192.168.1.200
neigh=192.168.1.202
proxmox=yes
`

func TestParse(t *testing.T) {
	f, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if f.Node != "pve" || f.Cores != 8 || len(f.Guests) != 3 || f.AvailMiB != 20480 {
		t.Fatalf("%+v", f)
	}
	if got := f.BestStorage(); got != "local-lvm" {
		t.Error("storage", got)
	}
	if got := f.FreeVMID(200, 1); got != 210 {
		t.Error("vmid", got)
	}
	// .200 and .202 are in use, two in a row are free only from .203
	if got := f.FreeIP(2); got != "192.168.1.203" {
		t.Error("ip", got)
	}
	if p := Recommend(f); p.Workers != 1 || p.Total() > f.Usable() {
		t.Errorf("%+v", p)
	}
	if _, err := Parse("node=x\nmemtotal=1000000\n"); err == nil {
		t.Error("a server without Proxmox was accepted")
	}
}

func TestFreeIPStaysInTheNetwork(t *testing.T) {
	f, _ := Parse(strings.Replace(sample, "192.168.1.10/24", "192.168.1.10/26", 1))
	if got := f.FreeIP(1); got != "" {
		t.Error("outside of the network:", got)
	}
}

func TestRecommendSmall(t *testing.T) {
	if p := Recommend(Facts{AvailMiB: 2000, Cores: 2}); !p.Tight {
		t.Errorf("%+v", p)
	}
	if p := Recommend(Facts{AvailMiB: 7000, Cores: 2}); p.Workers != 0 || p.CPMem != 6144 {
		t.Errorf("%+v", p)
	}
}

func TestCreateToken(t *testing.T) {
	id, secret, err := CreateToken(func(string) (string, error) {
		return "warning: something\n{\"full-tokenid\":\"root@pam!proxkube-lab\",\"info\":\"x\",\"value\":\"s3cret\"}\n", nil
	}, "lab")
	if err != nil || id != "root@pam!proxkube-lab" || secret != "s3cret" {
		t.Fatal(id, err)
	}
	_, _, err = CreateToken(func(string) (string, error) { return `{"value":"s3cret"}`, errors.New("exit 1") }, "lab")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Error(err)
	}
	if _, _, err := CreateToken(nil, "a; rm -rf /"); err == nil {
		t.Error("unsafe name accepted")
	}
}
