package hetzner

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Disk is one disk of the server.
type Disk struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	Rotational bool   `json:"rota"`
	Removable  bool   `json:"rm"`
	Type       string `json:"type"`
	Transport  string `json:"tran"`
}

// Facts is what the rescue system reports about the machine.
type Facts struct {
	Arch   string
	KVM    bool
	UEFI   bool
	RAMMiB int
	Cores  int
	Image  string
	Disks  []Disk
}

const factsScript = `echo "arch=$(uname -m)"
grep -qE 'vmx|svm' /proc/cpuinfo && echo kvm=1
[ -d /sys/firmware/efi ] && echo uefi=1
awk '/MemTotal/{print "ram=" int($2/1024)}' /proc/meminfo
echo "cores=$(nproc)"
for d in /root/images /root/.oldroot/nfs/images; do ls -d "$d"/Debian-* 2>/dev/null && break; done | sed 's/^/image=/'
echo "disks=$(lsblk -bdnJ -o NAME,SIZE,ROTA,RM,TYPE,TRAN | tr -d '\n')"
`

var debianImage = regexp.MustCompile(`/Debian-(13\w*-trixie|trixie-latest)-amd64-base\.tar\.(gz|xz|zst|bz2)$`)

func parseFacts(out string) (Facts, error) {
	var f Facts
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "arch":
			f.Arch = v
		case "kvm":
			f.KVM = true
		case "uefi":
			f.UEFI = true
		case "ram":
			f.RAMMiB, _ = strconv.Atoi(v)
		case "cores":
			f.Cores, _ = strconv.Atoi(v)
		case "image":
			if debianImage.MatchString(v) && v > f.Image {
				f.Image = v
			}
		case "disks":
			var d struct {
				Blockdevices []Disk `json:"blockdevices"`
			}
			if err := json.Unmarshal([]byte(v), &d); err != nil {
				return f, fmt.Errorf("cannot read the disk list: %w", err)
			}
			f.Disks = d.Blockdevices
		}
	}
	return f, nil
}

// check refuses machines that cannot run the cluster – before anything is erased.
func (f Facts) check() error {
	switch {
	case f.Arch != "x86_64":
		return fmt.Errorf("processor %q: Proxmox VE needs x86_64", f.Arch)
	case !f.KVM:
		return fmt.Errorf("the CPU offers no virtualization (vmx/svm) – cloud servers cannot run Proxmox VMs, it takes a dedicated server")
	case f.RAMMiB < MinRAMGB*1024*9/10:
		return fmt.Errorf("only %d MB RAM, at least %d GB are needed", f.RAMMiB, MinRAMGB)
	case f.Image == "":
		return fmt.Errorf("the rescue system offers no Debian 13 image")
	}
	return nil
}

// pickDisks chooses the disks for the system: the fastest class with the most
// usable space. The rest stays untouched.
func pickDisks(all []Disk) (use, rest []Disk, err error) {
	var usable []Disk
	for _, d := range all {
		if d.Type == "disk" && !d.Removable && d.Transport != "usb" && d.Size >= 100e9 && !strings.HasPrefix(d.Name, "loop") {
			usable = append(usable, d)
		}
	}
	if len(usable) == 0 {
		return nil, nil, fmt.Errorf("no usable disk found (at least 100 GB)")
	}
	groups := groupDisks(usable)
	sort.SliceStable(groups, func(i, j int) bool { return groupScore(groups[i]) > groupScore(groups[j]) })
	use = groups[0]
	if len(use) > 3 && len(use)%2 == 1 {
		use = use[:len(use)-1] // RAID 10 in pairs
	}
	sort.Slice(use, func(i, j int) bool { return use[i].Name < use[j].Name })
	for _, d := range usable {
		if !slices.Contains(use, d) {
			rest = append(rest, d)
		}
	}
	return use, rest, nil
}

// groupDisks sorts disks into groups of one kind and (nearly) one size.
func groupDisks(disks []Disk) [][]Disk {
	var groups [][]Disk
	sort.SliceStable(disks, func(i, j int) bool { return disks[i].Size > disks[j].Size })
	for _, d := range disks {
		i := slices.IndexFunc(groups, func(g []Disk) bool {
			return g[0].Rotational == d.Rotational && float64(d.Size) >= 0.95*float64(g[0].Size)
		})
		if i >= 0 {
			groups[i] = append(groups[i], d)
		} else {
			groups = append(groups, []Disk{d})
		}
	}
	return groups
}

// groupScore prefers SSDs over hard disks and mirrored disks over a single one.
func groupScore(g []Disk) float64 {
	score := float64(usableBytes(g)) / 1e15 // below 1 for anything Hetzner sells
	if len(g) > 1 {
		score += 2
	}
	if !g[0].Rotational {
		score += 4
	}
	return score
}

// raidLevel is the software RAID for n equal disks (-1 = none).
func raidLevel(n int) int {
	switch {
	case n < 2:
		return -1
	case n == 2:
		return 1
	case n == 3:
		return 5
	}
	return 10
}

func usableBytes(g []Disk) int64 {
	n, size := int64(len(g)), g[len(g)-1].Size
	switch raidLevel(len(g)) {
	case 1:
		return size
	case 5:
		return size * (n - 1)
	case 10:
		return size * n / 2
	}
	return size
}

// rootGB is the size of the system volume. Images, backups and ISO files live
// there; everything else becomes VM storage.
func rootGB(total int64) int {
	if total >= 400e9 {
		return 100
	}
	return 40
}

// installConfig renders the installimage config.
func installConfig(f Facts, disks []Disk, node string) string {
	var b strings.Builder
	for i, d := range disks {
		fmt.Fprintf(&b, "DRIVE%d /dev/%s\n", i+1, d.Name)
	}
	if lvl := raidLevel(len(disks)); lvl >= 0 {
		fmt.Fprintf(&b, "SWRAID 1\nSWRAIDLEVEL %d\n", lvl)
	} else {
		b.WriteString("SWRAID 0\n")
	}
	b.WriteString("BOOTLOADER grub\nHOSTNAME " + node + ".proxkube.internal\n")
	if f.UEFI {
		b.WriteString("PART /boot/efi esp 256M\n")
	}
	b.WriteString("PART /boot ext3 1024M\nPART lvm vg0 all\n")
	fmt.Fprintf(&b, "LV vg0 root / ext4 %dG\nLV vg0 swap swap swap 8G\n", rootGB(usableBytes(disks)))
	fmt.Fprintf(&b, "IMAGE %s\n", f.Image)
	return b.String()
}

// nodeName is the Proxmox node name (and hostname) of a single server.
const nodeName = "pve"

// Sizes is the VM plan for the cluster on one server.
type Sizes struct {
	CPCores, CPMemory, Workers, WorkerCores, WorkerMemory, WorkerDiskGB int
}

// PlanSizes divides the machine: 4 GB (plus 3 %) stay with Proxmox, the control
// plane gets 4 GB, workers share the rest.
func PlanSizes(ramMiB, cores, poolGB int) Sizes {
	s := Sizes{CPCores: 2, CPMemory: 4096, Workers: 1, WorkerCores: max(2, min(cores, 16)), WorkerDiskGB: 50}
	free := ramMiB*97/100 - 4096 - s.CPMemory
	if free > 40*1024 {
		s.Workers = 2
	}
	if free >= 56*1024 {
		s.CPMemory, s.CPCores, free = 8192, 4, free-4096
	}
	s.WorkerMemory = max(4096, min(free/s.Workers, 64*1024)/512*512)
	// Thin provisioned, but the promised space should exist: 50 GB control plane, 10 GB template, 20 % air.
	s.WorkerDiskGB = max(50, min((poolGB*8/10-60)/s.Workers, 500))
	return s
}
