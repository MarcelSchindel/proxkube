#!/bin/bash
# Restarts the control plane of this node, so that it reads its new certificates.
set -u
M=${PROXKUBE_ROOT:-}/etc/kubernetes/manifests
HOLD=${PROXKUBE_ROOT:-}/etc/kubernetes/proxkube-cert-rotate
PODS="kube-apiserver kube-controller-manager kube-scheduler etcd"

# Ids of the running containers of a control-plane pod. Fails when containerd
# does not answer: "unknown" must never count as "stopped". crictl is no option,
# newer kubeadm packages do not bring it along.
running() {
  ids=$(ctr -n k8s.io containers ls -q "labels.\"io.kubernetes.container.name\"==$1,labels.\"io.kubernetes.pod.namespace\"==kube-system" 2>/dev/null) || return 1
  tasks=$(ctr -n k8s.io tasks ls 2>/dev/null) || return 1
  for i in $ids; do echo "$tasks" | awk -v i="$i" '$1 == i && $3 != "STOPPED" {print $1}'; done
}

release() { [ ! -d "$HOLD" ] || { mv "$HOLD"/*.yaml "$M/" 2>/dev/null; rmdir "$HOLD"; }; }
trap release EXIT # whatever happens, the control plane must come back
trap 'exit 1' HUP INT TERM

running etcd >/dev/null || { echo "containerd does not answer"; exit 1; }
mkdir -p "$HOLD"
for p in $PODS; do [ ! -f "$M/$p.yaml" ] || mv "$M/$p.yaml" "$HOLD/" || exit 1; done
# Only a container that has ended reads the certificates again.
for _ in $(seq "${PROXKUBE_WAIT:-120}"); do
  left=""
  for p in $PODS; do
    r=$(running "$p") || r=unknown
    [ -z "$r" ] || left="$left $p"
  done
  [ -n "$left" ] || exit 0
  sleep 1
done
echo "still running:$left"
exit 1
