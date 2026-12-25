#!/bin/bash
# One step of a cluster restore on one control plane: restore.sh <step> <id> …
# proxkube runs each step on all control planes before it goes on to the next.
# The new data is complete before anything stops, and the old data stays.
set -u
STEP=$1 ID=$2
shift 2
K=${PROXKUBE_ROOT:-}/etc/kubernetes
LIB=${PROXKUBE_ROOT:-}/var/lib
HOLD=$K/proxkube-restore-$ID
NEW=$LIB/etcd-new-$ID
OLD=$LIB/etcd-prerestore-$ID
SNAP=$LIB/proxkube-restore-$ID.db
WAIT=${PROXKUBE_WAIT:-180}
PODS="kube-apiserver kube-controller-manager kube-scheduler etcd"

die() { echo "$*"; exit 1; }
manifest() { if [ -f "$K/manifests/etcd.yaml" ]; then echo "$K/manifests/etcd.yaml"; else echo "$HOLD/etcd.yaml"; fi; }
flag() { sed -n "s/^ *- --$1=//p" "$(manifest)" | head -1; }
# Ids of the running containers of a control-plane pod. Fails when containerd
# does not answer: "unknown" must never count as "stopped". crictl is no option,
# newer kubeadm packages do not bring it along.
running() {
  ids=$(ctr -n k8s.io containers ls -q "labels.\"io.kubernetes.container.name\"==$1,labels.\"io.kubernetes.pod.namespace\"==kube-system" 2>/dev/null) || return 1
  tasks=$(ctr -n k8s.io tasks ls 2>/dev/null) || return 1
  for i in $ids; do echo "$tasks" | awk -v i="$i" '$1 == i && $3 != "STOPPED" {print $1}'; done
}

gone() {
  for _ in $(seq "$WAIT"); do
    left=""
    for p in $PODS; do
      r=$(running "$p") || { echo "containerd does not answer"; return 1; }
      [ -z "$r" ] || left="$left $p"
    done
    [ -z "$left" ] && return 0
    sleep 1
  done
  echo "still running after $WAIT s:$left"
  return 1
}

hold() { # static pods stop when their manifest is gone
  mkdir -p "$HOLD"
  for p in $PODS; do [ ! -f "$K/manifests/$p.yaml" ] || mv "$K/manifests/$p.yaml" "$HOLD/" || return 1; done
}

release() { for p in "$@"; do [ ! -f "$HOLD/$p.yaml" ] || mv "$HOLD/$p.yaml" "$K/manifests/" || return 1; done; }

ctl() {
  c=$(running etcd | head -1)
  [ -n "$c" ] && ctr -n k8s.io tasks exec --exec-id "proxkube-$$-$RANDOM" "$c" etcdctl --endpoints=https://127.0.0.1:2379 --cacert=/etc/kubernetes/pki/etcd/ca.crt \
    --cert=/etc/kubernetes/pki/etcd/server.crt --key=/etc/kubernetes/pki/etcd/server.key "$@" 2>/dev/null
}

healthy() {
  for _ in $(seq "$WAIT"); do
    ctl endpoint health >/dev/null && return 0
    sleep 1
  done
  echo "etcd is not healthy after $WAIT s"
  return 1
}

case $STEP in
member) # name and peer address, as kubeadm has set them
  name=$(flag name) peer=$(flag initial-advertise-peer-urls)
  [ -n "$name" ] && [ -n "$peer" ] || die "no etcd member found in $(manifest)"
  running etcd >/dev/null || die "containerd does not answer"
  echo "MEMBER $name=$peer"
  echo "COUNT $(ctl member list | wc -l)" # 0 when etcd does not answer
  ;;
leftover) # what an interrupted restore has left: OPEN <id> or DONE <id>
  for d in "$K"/proxkube-restore-*; do
    [ -d "$d" ] || continue
    if [ -n "$(ls -A "$d")" ]; then echo "OPEN ${d##*/proxkube-restore-}"; else echo "DONE ${d##*/proxkube-restore-}"; fi
  done
  ;;
prepare) # <sha256> <all members>
  echo "$1  $SNAP" | sha256sum -c --quiet - || die "the snapshot arrived damaged"
  image=$(sed -n 's/^ *image: *//p' "$(manifest)" | head -1)
  need=$(($(stat -c %s "$SNAP") * 3 / 1024 + 102400))
  [ "$(df -Pk "$LIB" | awk 'NR==2{print $4}')" -ge "$need" ] || die "not enough free space in $LIB"
  etcdutl() { ctr -n k8s.io run --rm --mount "type=bind,src=$LIB,dst=/hostlib,options=rbind:rw" "$image" "proxkube-restore-$ID-$RANDOM" etcdutl "$@"; }
  rm -rf "$NEW"
  # Without the bump, controllers would trust what they have cached: the
  # revisions of the old state are higher than those of the snapshot.
  bump=""
  etcdutl snapshot restore --help 2>&1 | grep -q bump-revision && bump="--bump-revision 1000000000 --mark-compacted"
  # shellcheck disable=SC2086 # two options
  etcdutl snapshot restore "/hostlib/${SNAP##*/}" --data-dir "/hostlib/${NEW##*/}" --name "$(flag name)" \
    --initial-advertise-peer-urls "$(flag initial-advertise-peer-urls)" --initial-cluster "$2" --initial-cluster-token "proxkube-$ID" $bump 2>&1 | tail -3
  [ -f "$NEW/member/snap/db" ] || die "etcdutl did not write the new data"
  chmod 700 "$NEW"
  ;;
stop) hold && gone || die "could not stop the control plane" ;;
swap)
  [ -d "$NEW" ] && [ ! -e "$OLD" ] || die "nothing prepared"
  mv "$LIB/etcd" "$OLD" && mv "$NEW" "$LIB/etcd" || die "could not swap the data"
  ;;
start-etcd) release etcd || die "could not start etcd" ;;
wait-etcd) healthy || exit 1 ;;
start-rest) release kube-apiserver kube-controller-manager kube-scheduler || die "could not start the control plane" ;;
undo) # back to the state before the restore, from any step
  if [ -d "$OLD" ]; then
    hold && gone || die "could not stop the control plane"
    rm -rf "$LIB/etcd-failed-$ID"
    [ ! -e "$LIB/etcd" ] || mv "$LIB/etcd" "$LIB/etcd-failed-$ID"
    mv "$OLD" "$LIB/etcd" || die "the old data is still in $OLD"
  fi
  # shellcheck disable=SC2086 # one word per pod
  release $PODS || die "the manifests are still in $HOLD"
  ;;
clean) rm -rf "$SNAP" "$NEW" && { [ ! -d "$HOLD" ] || rmdir "$HOLD"; } ;;
*) die "unknown step $STEP" ;;
esac
