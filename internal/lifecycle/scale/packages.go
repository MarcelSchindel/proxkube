package scale

import (
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"
)

// runtimeScript installs containerd on Ubuntu and Debian, on PCs and on ARM
// devices such as a Raspberry Pi. A containerd that came with Docker stays, but
// its interface for Kubernetes is switched on.
const runtimeScript = `
. /etc/os-release
arch=$(dpkg --print-architecture)
case "$arch" in amd64|arm64) ;; *) echo "this processor ($arch) is not supported by Kubernetes, it needs a 64-bit system"; exit 1 ;; esac
if [ -f /sys/fs/cgroup/cgroup.controllers ] && ! grep -qw memory /sys/fs/cgroup/cgroup.controllers; then
  echo "the kernel does not limit memory, which Kubernetes needs. On a Raspberry Pi add to the end of the line in /boot/firmware/cmdline.txt:"
  echo "  cgroup_enable=memory cgroup_memory=1"
  echo "and restart it"
  exit 1
fi
export DEBIAN_FRONTEND=noninteractive
if ! command -v containerd >/dev/null 2>&1; then
  case "$ID" in
    ubuntu|debian) distro=$ID codename=${VERSION_CODENAME:-} ;;
    *) if [ -n "${UBUNTU_CODENAME:-}" ]; then distro=ubuntu codename=$UBUNTU_CODENAME; else distro=debian codename=${DEBIAN_CODENAME:-${VERSION_CODENAME:-}}; fi ;;
  esac
  sudo apt-get update -qq -o DPkg::Lock::Timeout=300
  sudo -E apt-get install -y -qq --no-install-recommends -o DPkg::Lock::Timeout=300 ca-certificates curl gpg
  sudo mkdir -p /etc/apt/keyrings
  curl -fsSL "https://download.docker.com/linux/$distro/gpg" | sudo gpg --batch --yes --dearmor -o /etc/apt/keyrings/docker.gpg
  sudo chmod a+r /etc/apt/keyrings/docker.gpg
  echo "deb [arch=$arch signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/$distro $codename stable" | sudo tee /etc/apt/sources.list.d/docker.list >/dev/null
  sudo apt-get update -qq -o DPkg::Lock::Timeout=300
  sudo -E apt-get install -y -qq --no-install-recommends -o DPkg::Lock::Timeout=300 containerd.io
fi
if ! grep -q "SystemdCgroup = true" /etc/containerd/config.toml 2>/dev/null || grep -Eq '^ *disabled_plugins *=.*cri' /etc/containerd/config.toml; then
  sudo mkdir -p /etc/containerd
  [ ! -f /etc/containerd/config.toml ] || sudo cp /etc/containerd/config.toml /etc/containerd/config.toml.before-proxkube
  containerd config default | sed "s/SystemdCgroup = false/SystemdCgroup = true/" | sudo tee /etc/containerd/config.toml >/dev/null
fi
sudo -E apt-get install -y -qq --no-install-recommends -o DPkg::Lock::Timeout=300 conntrack socat nfs-common ca-certificates curl gpg
`

// packagesScript brings a node to exactly the version of the cluster. The VM
// template can contain an older one, and kubeadm only joins its own version.
func packagesScript(version string) string {
	v := "v" + strings.TrimPrefix(strings.TrimSpace(version), "v")
	return runtimeScript + `
if [ "$(kubeadm version -o short 2>/dev/null)" != "` + v + `" ] || ! command -v kubelet >/dev/null 2>&1; then
` + upgrade.PackagesScript(v) + `fi
`
}
