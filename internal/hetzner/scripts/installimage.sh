#!/bin/bash
# Runs in the rescue system: installs Debian without any questions.
set -e
export TERM=xterm
II=/root/.oldroot/nfs/install/installimage
[ -x "$II" ] || { echo "installimage not found – is this the Hetzner rescue system?"; exit 1; }
# If installimage dislikes the config it opens an editor, again and again.
# Nobody is there to use it, so the editor ends the run instead.
mkdir -p bin
cat > bin/mcedit <<'EOS'
#!/bin/bash
echo "installimage rejected the config"
touch /root/.proxkube/rejected
kill "$(cat /root/.proxkube/installimage.pid)"
EOS
chmod +x bin/mcedit
rm -f rejected
cat > install.conf <<'EOS'
@@CONFIG@@
EOS
cat > post-install.sh <<'EOS'
@@POST_INSTALL@@
EOS
PATH="$PWD/bin:$PATH" timeout 3000 bash -c 'echo $$ > installimage.pid; exec "$0" -a -c /root/.proxkube/install.conf' "$II" || rc=$?
[ ! -e rejected ] || exit 1
[ "${rc:-0}" = 0 ] || { echo "--- /root/debug.txt"; tail -n 30 /root/debug.txt; exit "$rc"; }

# installimage can run a script in the new system itself (-x), but swallows its
# output – and with it the host key and every error. So do it here.
echo "Finishing the new system"
vgchange -ay vg0 >/dev/null
mkdir -p target
mount /dev/vg0/root target
trap 'umount target' EXIT
cp post-install.sh target/root/proxkube-post-install.sh
chroot target /bin/bash /root/proxkube-post-install.sh
rm -f target/root/proxkube-post-install.sh
sync
