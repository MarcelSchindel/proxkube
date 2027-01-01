// Package hostsetup prepares the first configuration: it looks at a Proxmox
// server over SSH, suggests sizes that fit next to what already runs there, and
// creates the API token.
package hostsetup

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Storage is a Proxmox storage that can hold VM disks.
type Storage struct {
	Name, Type string
	AvailKiB   int64
}

// Guest is a VM or container that is already there.
type Guest struct {
	ID      int
	Name    string
	Running bool
	MemMiB  int64
}

// Facts is what the server told about itself.
type Facts struct {
	Node, Gateway    string
	Bridge           netip.Prefix // address of vmbr0, invalid when there is none
	MemMiB, AvailMiB int64
	Cores            int
	Storages         []Storage
	Guests           []Guest
	taken            map[netip.Addr]bool
}

// Script prints the facts as key=value lines.
const Script = `echo node=$(hostname); ` +
	`awk '/MemTotal/{print "memtotal="$2} /MemAvailable/{print "memavail="$2}' /proc/meminfo; ` +
	`echo cores=$(nproc); ` +
	`ip -4 -o addr show vmbr0 2>/dev/null | awk '{print "bridge="$4; exit}'; ` +
	`ip route | awk '/^default/{print "gateway="$3; exit}'; ` +
	`pvesm status -content images 2>/dev/null | awk 'NR>1 && $3=="active"{print "storage="$1","$2","$6}'; ` +
	`qm list 2>/dev/null | awk 'NR>1{print "vm="$1","$2","$3","$4}'; ` +
	`pct list 2>/dev/null | awk 'NR>1{print "vm="$1","$NF","$2",0"}'; ` +
	`ip -4 neigh show dev vmbr0 2>/dev/null | awk '$NF!="FAILED"{print "neigh="$1}'; ` +
	`command -v pveum >/dev/null && echo proxmox=yes`

// Parse reads the output of Script.
func Parse(out string) (Facts, error) {
	f := Facts{taken: map[netip.Addr]bool{}}
	num := func(s string) int64 { n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); return n }
	take := func(s string) {
		if a, err := netip.ParseAddr(s); err == nil {
			f.taken[a] = true
		}
	}
	isProxmox := false
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		p := strings.Split(v, ",")
		switch k {
		case "proxmox":
			isProxmox = true
		case "node":
			f.Node = v
		case "memtotal":
			f.MemMiB = num(v) / 1024
		case "memavail":
			f.AvailMiB = num(v) / 1024
		case "cores":
			f.Cores = int(num(v))
		case "gateway":
			f.Gateway = v
			take(v)
		case "neigh":
			take(v)
		case "bridge":
			if b, err := netip.ParsePrefix(v); err == nil {
				f.Bridge = b
				f.taken[b.Addr()] = true
			}
		case "storage":
			if len(p) == 3 {
				f.Storages = append(f.Storages, Storage{p[0], p[1], num(p[2])})
			}
		case "vm":
			if len(p) == 4 && num(p[0]) > 0 {
				f.Guests = append(f.Guests, Guest{int(num(p[0])), p[1], p[2] == "running", num(p[3])})
			}
		}
	}
	if !isProxmox || f.MemMiB == 0 {
		return f, errors.New("this server does not answer like Proxmox VE")
	}
	return f, nil
}

// BestStorage is the one with snapshots and the most room.
func (f Facts) BestStorage() string {
	if len(f.Storages) == 0 {
		return ""
	}
	good := func(s Storage) int {
		if s.Type == "lvmthin" || s.Type == "zfspool" {
			return 1
		}
		return 0
	}
	return slices.MaxFunc(f.Storages, func(a, b Storage) int {
		if g := good(a) - good(b); g != 0 {
			return g
		}
		return int(a.AvailKiB/1024 - b.AvailKiB/1024)
	}).Name
}

// FreeVMID finds count free numbers in a row, from start on.
func (f Facts) FreeVMID(start, count int) int {
	used := map[int]bool{9000: true} // the template
	for _, g := range f.Guests {
		used[g.ID] = true
	}
next:
	for b := start; b < 8900; b += 10 {
		for id := b; id < b+count; id++ {
			if used[id] {
				continue next
			}
		}
		return b
	}
	return start
}

// FreeIP finds count addresses in a row at which nobody answered the server.
// That is a good guess, not a promise: a device that is off does not answer.
func (f Facts) FreeIP(count int) string {
	if !f.Bridge.IsValid() || !f.Bridge.Addr().Is4() {
		return ""
	}
	b := f.Bridge.Masked().Addr().As4()
	self := f.Bridge.Addr().As4()
	b[2] = self[2]
next:
	for last := 200; last+count-1 <= 239; last++ {
		for i := range count {
			b[3] = byte(last + i)
			if a := netip.AddrFrom4(b); f.taken[a] || !f.Bridge.Contains(a) {
				continue next
			}
		}
		b[3] = byte(last)
		return netip.AddrFrom4(b).String()
	}
	return ""
}

// Plan is a suggestion for the sizes.
type Plan struct {
	CPMem, CPCores, Workers, WorkerMem, WorkerCores int
	Tight                                           bool
}

// Total is the memory of all VMs together.
func (p Plan) Total() int { return p.CPMem + p.Workers*p.WorkerMem }

// Usable is the memory new VMs may take; 512 MB stay for Proxmox.
func (f Facts) Usable() int { return max(int(f.AvailMiB)-512, 0) }

// Recommend suggests one node up to 12 GB, and a worker of its own above.
func Recommend(f Facts) Plan {
	usable, cores := f.Usable(), max(min(f.Cores, 4), 1)
	round := func(n int) int { return n / 512 * 512 }
	switch {
	case usable < 3072:
		return Plan{CPMem: 3072, CPCores: min(cores, 2), Tight: true}
	case usable < 12288:
		return Plan{CPMem: min(round(usable), 8192), CPCores: cores}
	}
	return Plan{CPMem: 4096, CPCores: min(cores, 2), Workers: 1, WorkerMem: min(round(usable-4096), 12288), WorkerCores: cores}
}

var (
	safeName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	tokenOut = regexp.MustCompile(`\{[^{}]*"value"[^{}]*\}`)
)

// CreateToken makes an API token with the rights of root: proxkube creates,
// changes and moves VMs with it. One of the same name is replaced, because
// Proxmox shows the secret only once.
func CreateToken(run func(string) (string, error), cluster string) (id, secret string, err error) {
	if !safeName.MatchString(cluster) {
		return "", "", fmt.Errorf("invalid cluster name %q", cluster)
	}
	name := "proxkube-" + cluster
	out, err := run(fmt.Sprintf("pveum user token remove root@pam %[1]s >/dev/null 2>&1; pveum user token add root@pam %[1]s --privsep 0 --comment proxkube --output-format json", name))
	var t struct {
		ID    string `json:"full-tokenid"`
		Value string `json:"value"`
	}
	if err != nil { // the output is left out, it could contain the secret
		return "", "", fmt.Errorf("create the API token %s: %w", name, err)
	}
	if json.Unmarshal([]byte(tokenOut.FindString(out)), &t) != nil || t.Value == "" {
		return "", "", fmt.Errorf("create the API token %s: Proxmox gave no answer that can be read", name)
	}
	if t.ID == "" {
		t.ID = "root@pam!" + name
	}
	return t.ID, t.Value, nil
}
