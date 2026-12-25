#!/bin/bash
# Keeps the VM storage usable while a new server is busy. Creating a volume needs
# an answer from udev. If the disks are so busy that it takes longer than three
# minutes, udev drops the answer, and LVM waits for it forever with the volume
# group locked: no VM can be created any more until someone steps in.

# Write early and in small portions: with the default of 20 % of the memory,
# gigabytes pile up and then block the disks for minutes.
cat > /etc/sysctl.d/99-proxkube-disk.conf <<EOS
vm.dirty_background_bytes=67108864
vm.dirty_bytes=268435456
EOS
sysctl -q -p /etc/sysctl.d/99-proxkube-disk.conf

# Late is better than never
install -d /etc/udev/udev.conf.d
echo "event_timeout=1800" > /etc/udev/udev.conf.d/proxkube.conf
systemctl restart systemd-udevd

# The disks are still being mirrored: leave most of their speed to the VMs for
# three hours or until the next restart.
if grep -qE 'resync|recovery' /proc/mdstat 2>/dev/null; then
  max=$(cat /proc/sys/dev/raid/speed_limit_max)
  if echo 20000 > /proc/sys/dev/raid/speed_limit_max 2>/dev/null; then
    systemd-run --quiet --on-active=3h --unit=proxkube-raid-speed bash -c "echo $max > /proc/sys/dev/raid/speed_limit_max" 2>/dev/null ||
      echo "$max" > /proc/sys/dev/raid/speed_limit_max
  fi
fi

# Tell the SSDs what is free, used ones are slow otherwise
fstrim / 2>/dev/null || true
