#!/bin/bash
# Runs inside the freshly installed Debian (chroot), before the first boot.
# The host key is printed through the already verified SSH connection, so the
# first login to the new system does not have to trust blindly.
set -e
install -d -m 700 /root/.ssh
touch /root/.ssh/authorized_keys
grep -qF '@@PUBLIC_KEY@@' /root/.ssh/authorized_keys || echo '@@PUBLIC_KEY@@' >> /root/.ssh/authorized_keys
chmod 600 /root/.ssh/authorized_keys
install -d /etc/ssh/sshd_config.d
printf 'PasswordAuthentication no\nKbdInteractiveAuthentication no\nPermitRootLogin prohibit-password\n' > /etc/ssh/sshd_config.d/00-proxkube.conf
[ -f /etc/ssh/ssh_host_ed25519_key.pub ] || ssh-keygen -q -t ed25519 -N '' -f /etc/ssh/ssh_host_ed25519_key
echo "installed by proxkube" > /etc/proxkube-hetzner
echo "PK_HOSTKEY $(cut -d' ' -f1,2 /etc/ssh/ssh_host_ed25519_key.pub)"
echo "PK_POST_OK"
