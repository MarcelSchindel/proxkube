# The Proxmox packages pull in grub-efi-amd64 and push out grub-pc. A machine
# that starts by BIOS would not boot any more, so put grub-pc back on the system
# disks (and only on those).
fix_boot() {
  if [ -d /sys/firmware/efi ]; then
    update-grub >/dev/null 2>&1 || true
    return 0
  fi
  local disks
  disks=$(lsblk -nspo NAME,TYPE "$(findmnt -no SOURCE /boot)" | awk '$2=="disk"{print $1}' | grep -oE '/dev/[a-z0-9]+' | sort -u)
  [ -n "$disks" ] || { echo "cannot find the boot disks – not rebooting"; return 1; }
  echo "BIOS boot: writing the boot loader to $(echo $disks)"
  echo "grub-pc grub-pc/install_devices multiselect $(echo $disks | sed 's/ /, /g')" | debconf-set-selections
  $APT install grub-pc
  local d
  for d in $disks; do grub-install "$d" || return 1; done
  update-grub
}
