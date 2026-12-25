# Waits until the control plane of THIS node works again, its etcd included.
# Asking the cluster address proves nothing: another control plane answers there.
_n=0
until [ "$(curl -sk --max-time 5 https://127.0.0.1:6443/readyz 2>/dev/null)" = ok ]; do
  _n=$((_n + 1))
  if [ $_n -ge "${PROXKUBE_WAIT:-150}" ]; then
    echo "the control plane of this node is not ready:"
    curl -sk --max-time 5 'https://127.0.0.1:6443/readyz?verbose' 2>&1 | grep -v '^\[+\]' | head -5
    exit 1
  fi
  sleep 2
done
