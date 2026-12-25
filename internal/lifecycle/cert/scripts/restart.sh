#!/bin/bash
# Restarts the control plane of this node, so that it reads its new certificates.
set -u
M=${PROXKUBE_ROOT:-}/etc/kubernetes/manifests
HOLD=${PROXKUBE_ROOT:-}/etc/kubernetes/proxkube-cert-rotate
PODS="kube-apiserver kube-controller-manager kube-scheduler etcd"

release() { [ ! -d "$HOLD" ] || { mv "$HOLD"/*.yaml "$M/" 2>/dev/null; rmdir "$HOLD"; }; }
trap release EXIT # whatever happens, the control plane must come back
trap 'exit 1' HUP INT TERM

mkdir -p "$HOLD"
for p in $PODS; do [ ! -f "$M/$p.yaml" ] || mv "$M/$p.yaml" "$HOLD/" || exit 1; done
# Only a container that has ended reads the certificates again.
for _ in $(seq "${PROXKUBE_WAIT:-120}"); do
  left=""
  for p in $PODS; do [ -z "$(crictl ps --state running --name "^$p\$" -q 2>/dev/null)" ] || left="$left $p"; done
  [ -n "$left" ] || exit 0
  sleep 1
done
echo "still running:$left"
exit 1
