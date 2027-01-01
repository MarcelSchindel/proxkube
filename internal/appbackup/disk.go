package appbackup

import (
	"encoding/base64"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// disk.go – a disk in a Proxmox server as the target. The server gets a user
// that can only store files, and only with our key.

const diskUser = "proxkube-backup"

// Disk is a place on a Proxmox server.
type Disk struct {
	Host string `json:"host"`
	Path string `json:"path"`
	FS   string `json:"fs"`
	Free int64  `json:"free"`
	Size int64  `json:"size"`
	USB  bool   `json:"usb"`
	// Mounted is false for a disk that has to be mounted first.
	Mounted bool `json:"mounted"`
}

// DiskScript lists what is mounted besides the system, and disks that are not.
const DiskScript = `findmnt -rbno TARGET,FSTYPE,AVAIL,SIZE,SOURCE -t ext4,xfs,btrfs,zfs,nfs,nfs4,cifs | while read -r t f a s d; do
  case "$t $f $d" in "/mnt/"*|"/media/"*|"/srv/"*) ;; *" zfs rpool"*) continue;; *" zfs "*) ;; *) continue;; esac
  p=$(lsblk -no PKNAME "$d" 2>/dev/null | head -n1); tran=$(lsblk -dno TRAN "/dev/$p" 2>/dev/null)
  echo "mounted $t $f ${a:-0} ${s:-0} ${tran:-none}"
done
lsblk -rbno NAME,FSTYPE,SIZE,MOUNTPOINT,TYPE | while IFS=' ' read -r n f s m t; do
  case "$f" in ext4|xfs|btrfs|ntfs|exfat|vfat) ;; *) continue;; esac
  [ -n "$t" ] && [ "$m" != "" ] && continue
  p=$(lsblk -no PKNAME "/dev/$n" | head -n1); [ "$(lsblk -dno TRAN "/dev/${p:-$n}")" = usb ] && echo "off /dev/$n $f 0 $s usb"
done; true`

// ParseDisks reads the output of DiskScript.
func ParseDisks(host, out string) []Disk {
	var list []Disk
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) != 6 || f[0] != "mounted" && f[0] != "off" {
			continue
		}
		free, _ := strconv.ParseInt(f[3], 10, 64)
		size, _ := strconv.ParseInt(f[4], 10, 64)
		list = append(list, Disk{Host: host, Path: strings.ReplaceAll(f[1], `\x20`, " "), FS: f[2], Free: free, Size: size, USB: f[5] == "usb", Mounted: f[0] == "mounted"})
	}
	slices.SortStableFunc(list, func(a, b Disk) int { return rank(a) - rank(b) })
	return list
}

func rank(d Disk) int {
	switch {
	case d.Mounted && d.USB:
		return 0
	case d.Mounted:
		return 1
	}
	return 2
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// DiskSetup is the script that prepares the folder and the user on the server.
// A path that is on the system disk is refused: that is what happens when a
// disk is not mounted.
func DiskSetup(dir, cluster, publicKey string) string {
	folder := path.Join(dir, "proxkube-"+cluster)
	return fmt.Sprintf(`set -e
D=%s F=%s K=%s U=%s
[ -d "$D" ] || { echo "$D does not exist" >&2; exit 1; }
[ "$(findmnt -nro TARGET -T "$D")" != / ] || { echo "$D is on the system disk of the server. Is the backup disk mounted?" >&2; exit 1; }
id "$U" >/dev/null 2>&1 || useradd --system --create-home --home-dir "/var/lib/$U" --shell /bin/sh "$U"
H=$(getent passwd "$U" | cut -d: -f6)
mkdir -p "$H/.ssh" "$F"
touch "$H/.ssh/authorized_keys"
sed -i "/ proxkube-%s$/d" "$H/.ssh/authorized_keys"
echo "restrict,command=\"internal-sftp\" $K proxkube-%s" >> "$H/.ssh/authorized_keys"
chown -R "$U" "$H/.ssh"; chmod 700 "$H/.ssh"; chmod 600 "$H/.ssh/authorized_keys"
chown "$U" "$F" 2>/dev/null || true; chmod 700 "$F" 2>/dev/null || true
su "$U" -c "touch '$F/.try' && rm '$F/.try'" || { echo "$F cannot be written. The file system must know owners, such as ext4" >&2; exit 1; }
for k in /etc/ssh/ssh_host_*_key.pub; do cut -d' ' -f1,2 "$k"; done`, quote(dir), quote(folder), quote(publicKey), quote(diskUser), cluster, cluster)
}

// KnownHosts makes the file for ssh out of the keys of a server.
func KnownHosts(server, keys string) string {
	host, port, _ := strings.Cut(server, ":")
	name := host
	if port != "" && port != "22" {
		name = "[" + host + "]:" + port
	}
	var b strings.Builder
	for _, l := range strings.Split(keys, "\n") {
		if f := strings.Fields(l); len(f) == 2 && (strings.HasPrefix(f[0], "ssh-") || strings.HasPrefix(f[0], "ecdsa-")) {
			fmt.Fprintf(&b, "%s %s %s\n", name, f[0], f[1])
		}
	}
	return b.String()
}

// Pack and Unpack keep a text with several lines in one line of the config.
func Pack(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// Unpack is the opposite of Pack.
func Unpack(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	return string(b), err
}

// DiskTarget is the target for a folder prepared with DiskSetup.
func DiskTarget(ip, dir, cluster string) (Target, error) {
	return ParseTarget(SFTP, diskUser+"@"+ip+":"+dir, cluster)
}
