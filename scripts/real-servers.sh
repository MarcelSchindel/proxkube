#!/usr/bin/env bash
# Tries the production template on real servers, from the installation to the
# failure of a server. It writes down what worked, and stops before anything
# that needs the cluster when the cluster is not there.
#
#   scripts/real-servers.sh <config.env> [--install] [--failures]
#
#   without a flag  only looks: nothing is changed
#   --install       writes the template into the config and sets everything up
#   --failures      restores an app and switches servers' VMs off hard, one after
#                   the other. Only for a cluster without anything of value
#
# It never orders or cancels a server.
set -uo pipefail
cfg=${1:-}; shift || true
[ -f "$cfg" ] || { sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }
install=0 failures=0
for a in "$@"; do case $a in --install) install=1 ;; --failures) failures=1 ;; *) echo "unknown: $a"; exit 2 ;; esac; done
pk=${PROXKUBE:-proxkube}
export PKGO_TUI=false
out=real-servers-$(date +%Y%m%d-%H%M%S); mkdir -p "$out"
bad=0 n=0
step() { # name, command …
  local name=$1 t=$SECONDS log; shift; n=$((n + 1)); log=$out/$(printf '%02d' $n)-${name// /-}.log
  printf '%-38s ' "$name"
  if "$@" >"$log" 2>&1 </dev/null; then echo "ok    $((SECONDS - t)) s"; else echo "FAIL  $((SECONDS - t)) s  $log"; bad=$((bad + 1)); return 1; fi
}
p() { "$pk" --config "$cfg" "$@"; }

step "servers and network" p doctor
step "plan of the template" p production plan
if [ $install = 1 ]; then
  grep -q '^SECURITY_PROFILE="\?hardened' "$cfg" || step "write the template" p production setup || exit 1
  step "set up everything" p production up || exit 1
fi
step "cluster answers" p status --json || { echo "No cluster yet. Logs: $out"; exit 1; }
step "health" p health --json
step "security" p security --json
step "what a failure would mean" p ha status
step "backups by themselves" p backup-schedule status
if [ $failures = 1 ]; then
  step "cluster backup" p etcd-snap create
  step "cluster backup can be restored" p etcd-snap verify
  step "install an app" p app install mealie
  if grep -q '^APP_BACKUP_TARGET="\?[a-z]' "$cfg"; then
    step "back up the apps" p app-backup run && step "bring an app back" p app-backup restore mealie --yes
  else echo "app backup: no target, skipped"; fi
  step "every failure once" p ha test --all --yes
  step "health after that" p health --json
fi
# a check that fails is in the output, the command itself ends well
grep -l '"status": *"fail"' "$out"/*-health*.log "$out"/*-security.log 2>/dev/null | sed 's/^/red lines in: /'
echo "$bad of $n steps failed. Logs: $out"
[ $bad = 0 ]
