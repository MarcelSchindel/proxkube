#!/usr/bin/env bash
# proxkube-backup-etcd.sh  — managed by proxkube, do not edit
# Saves the etcd of this control plane: <dir> <how many to keep, 0 = all> [name]
# Every control plane saves its own, so one that is gone takes no backup along.
set -euo pipefail

BACKUP_DIR="${1:-/var/lib/etcd-backups}"
RETENTION="${2:-7}"
# to the minute: the copies of one run have the same name everywhere
NAME="${3:-etcd-snap-$(date -u +%Y%m%d-%H%M)00.db}"
LIB="${PROXKUBE_ROOT:-}/var/lib/etcd"

ID=$(crictl ps --state running --name '^etcd$' -q 2>/dev/null | head -1)
if [ -z "${ID}" ]; then
  echo "$(date -u +%FT%TZ)  ERROR: etcd is not running here" >&2
  exit 1
fi

# /var/lib/etcd is the same directory inside the container
trap 'rm -f "${LIB}/${NAME}" "${LIB}/${NAME}.part"' EXIT
echo "$(date -u +%FT%TZ)  saving ${NAME}"
crictl exec "${ID}" etcdctl \
  --endpoints=https://127.0.0.1:2379 \
  --cacert=/etc/kubernetes/pki/etcd/ca.crt \
  --cert=/etc/kubernetes/pki/etcd/server.crt \
  --key=/etc/kubernetes/pki/etcd/server.key \
  snapshot save "${LIB}/${NAME}" >/dev/null

mkdir -p "${BACKUP_DIR}"
mv "${LIB}/${NAME}" "${BACKUP_DIR}/${NAME}"
echo "$(date -u +%FT%TZ)  saved ${BACKUP_DIR}/${NAME} ($(stat -c %s "${BACKUP_DIR}/${NAME}") bytes)"

# retention — keep ${RETENTION} newest, rm the rest
[ "${RETENTION}" -gt 0 ] || exit 0
cd "${BACKUP_DIR}"
{ ls -1t etcd-snap-*.db 2>/dev/null || true; } | tail -n +$((RETENTION + 1)) | while read -r f; do
  rm -f -- "${f}" && echo "$(date -u +%FT%TZ)  removed ${f}"
done
