package hetzner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Details is everything known about one server: addresses from Robot, the rest
// from the machine itself.
type Details struct {
	Server   int      `json:"server"`
	Name     string   `json:"name"`
	Location string   `json:"location"`
	Traffic  string   `json:"traffic"`
	IPv4     []string `json:"ipv4"`
	IPv6     []string `json:"ipv6"`
	// Machine is nil when the server could not be asked; Problem says why.
	Machine *Machine `json:"machine,omitempty"`
	Problem string   `json:"problem,omitempty"`
}

// Machine is what the server reports about itself.
type Machine struct {
	CPU     string        `json:"cpu"`
	Threads int           `json:"threads"`
	RAMGB   int           `json:"ramGB"`
	OS      string        `json:"os"`
	Kernel  string        `json:"kernel"`
	Proxmox string        `json:"proxmox,omitempty"`
	Uptime  int           `json:"uptime"` // seconds
	Disks   []MachineDisk `json:"disks"`
	RAID    []RAID        `json:"raid"`
	NICs    []NIC         `json:"nics"`
}

// MachineDisk is one physical disk.
type MachineDisk struct {
	Name  string `json:"name"`
	Model string `json:"model"`
	GB    int64  `json:"gb"`
	Kind  string `json:"kind"` // NVMe, SSD, HDD
}

// RAID is one software RAID array.
type RAID struct {
	Name    string `json:"name"`
	Level   string `json:"level"`
	Healthy bool   `json:"healthy"`
	Syncing bool   `json:"syncing"`
}

// NIC is a network card, or a bridge of the Proxmox host.
type NIC struct {
	Name      string   `json:"name"`
	Bridge    bool     `json:"bridge"`
	Model     string   `json:"model,omitempty"`
	MAC       string   `json:"mac"`
	Up        bool     `json:"up"`
	Mbit      int      `json:"mbit,omitempty"`
	Addresses []string `json:"addresses"`
}

const detailsScript = `echo "cpu=$(sed -n 's/^model name[^:]*: //p' /proc/cpuinfo | head -1)"
echo "threads=$(nproc)"
awk '/MemTotal/{print "ram=" int($2/1048576+0.99)}' /proc/meminfo
. /etc/os-release; echo "os=$PRETTY_NAME"
echo "kernel=$(uname -r)"
echo "pve=$(pveversion 2>/dev/null | cut -d/ -f2)"
echo "uptime=$(cut -d. -f1 /proc/uptime)"
echo "disks=$(lsblk -bdnJ -o NAME,SIZE,ROTA,RM,TYPE,TRAN,MODEL | tr -d '\n')"
for m in /sys/block/md*/md; do [ -e "$m" ] && echo "raid=$(basename "$(dirname "$m")") $(cat "$m/level") $(cat "$m/degraded" 2>/dev/null || echo 0) $(cat "$m/sync_action" 2>/dev/null || echo idle)"; done
for i in /sys/class/net/*; do n=$(basename "$i")
  if [ -e "$i/device" ]; then echo "nic=$n|$(cat "$i/speed" 2>/dev/null || echo 0)|$(udevadm info -q property -p "$i" 2>/dev/null | sed -n 's/^ID_MODEL_FROM_DATABASE=//p')"
  elif [ -e "$i/bridge" ]; then case "$n" in fwbr*) ;; *) echo "bridge=$n";; esac; fi; done
echo "addr=$(ip -j addr | tr -d '\n')"
`

type ipLink struct {
	Name  string   `json:"ifname"`
	State string   `json:"operstate"`
	MAC   string   `json:"address"`
	Flags []string `json:"flags"`
	Addrs []struct {
		Local  string `json:"local"`
		Prefix int    `json:"prefixlen"`
		Scope  string `json:"scope"`
	} `json:"addr_info"`
}

func parseMachine(out string) (*Machine, error) {
	m := &Machine{Disks: []MachineDisk{}, RAID: []RAID{}, NICs: []NIC{}}
	links := map[string]ipLink{}
	for _, line := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		v = strings.TrimSpace(v)
		switch k {
		case "cpu":
			m.CPU = v
		case "threads":
			m.Threads, _ = strconv.Atoi(v)
		case "ram":
			m.RAMGB, _ = strconv.Atoi(v)
		case "os":
			m.OS = v
		case "kernel":
			m.Kernel = v
		case "pve":
			m.Proxmox = v
		case "uptime":
			m.Uptime, _ = strconv.Atoi(v)
		case "disks":
			m.Disks = append(m.Disks, parseDisks(v)...)
		case "raid":
			if f := strings.Fields(v); len(f) == 4 {
				m.RAID = append(m.RAID, RAID{Name: f[0], Level: f[1], Healthy: f[2] == "0", Syncing: f[3] == "resync" || f[3] == "recover"})
			}
		case "nic", "bridge":
			f := append(strings.SplitN(v, "|", 3), "", "")
			speed, _ := strconv.Atoi(f[1])
			m.NICs = append(m.NICs, NIC{Name: f[0], Bridge: k == "bridge", Mbit: max(speed, 0), Model: f[2], Addresses: []string{}})
		case "addr":
			var l []ipLink
			if err := json.Unmarshal([]byte(v), &l); err != nil {
				return nil, fmt.Errorf("cannot read the network addresses: %w", err)
			}
			for _, x := range l {
				links[x.Name] = x
			}
		}
	}
	if m.Threads == 0 {
		return nil, fmt.Errorf("the server gave no usable answer")
	}
	for i := range m.NICs {
		m.NICs[i].fill(links[m.NICs[i].Name])
	}
	return m, nil
}

func (n *NIC) fill(l ipLink) {
	n.MAC, n.Up = l.MAC, l.State == "UP"
	for _, a := range l.Addrs {
		if a.Scope == "link" { // fe80::, on every card and of no use here
			continue
		}
		n.Addresses = append(n.Addresses, fmt.Sprintf("%s/%d", a.Local, a.Prefix))
	}
	if n.Bridge && len(n.Addresses) > 0 {
		n.Up = true // a bridge without running VMs reports "unknown" or "down"
	}
}

func parseDisks(s string) []MachineDisk {
	var d struct {
		Blockdevices []struct {
			Disk
			Model string `json:"model"`
		} `json:"blockdevices"`
	}
	if json.Unmarshal([]byte(s), &d) != nil {
		return nil
	}
	var out []MachineDisk
	for _, b := range d.Blockdevices {
		if b.Type != "disk" || b.Removable || b.Size < 1e9 || strings.HasPrefix(b.Name, "zram") {
			continue
		}
		kind := "SSD"
		switch {
		case b.Transport == "nvme":
			kind = "NVMe"
		case b.Rotational:
			kind = "HDD"
		}
		out = append(out, MachineDisk{Name: b.Name, Model: strings.TrimSpace(b.Model), GB: b.Size / 1e9, Kind: kind})
	}
	return out
}

// Details collects what is known about a server. remote may be nil when this
// computer has never set it up (its host key is unknown then).
func (c *Client) Details(ctx context.Context, number int, remote Remote) (Details, error) {
	var raw struct {
		Server struct {
			Server
			Traffic string   `json:"traffic"`
			IPs     []string `json:"ip"`
			Subnets []struct {
				IP   string `json:"ip"`
				Mask string `json:"mask"`
			} `json:"subnet"`
		} `json:"server"`
	}
	if err := c.call(ctx, http.MethodGet, "/server/"+strconv.Itoa(number), nil, &raw); err != nil {
		return Details{}, err
	}
	s := raw.Server
	d := Details{Server: s.Number, Name: s.Product, Location: s.DC, Traffic: s.Traffic, IPv4: []string{}, IPv6: []string{}}
	d.IPv4 = append(d.IPv4, s.IPs...)
	if len(d.IPv4) == 0 && s.IP != "" {
		d.IPv4 = append(d.IPv4, s.IP)
	}
	for _, n := range s.Subnets {
		if net := n.IP + "/" + n.Mask; strings.Contains(n.IP, ":") {
			d.IPv6 = append(d.IPv6, net)
		} else {
			d.IPv4 = append(d.IPv4, net)
		}
	}
	if remote == nil {
		d.Problem = "proxkube has not set up this server from this computer, so it cannot ask it for its hardware"
		return d, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := remote.Run(ctx, "bash -s", detailsScript)
	if err == nil {
		d.Machine, err = parseMachine(out)
	}
	if err != nil {
		d.Problem = "the server does not answer right now (it may be restarting)"
	}
	return d, nil
}
