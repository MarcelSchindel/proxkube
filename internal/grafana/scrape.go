package grafana

// Monitors let Prometheus read Traefik, Longhorn and cert-manager. The charts
// could bring them too, but they are installed before Prometheus, when the
// cluster does not know this kind of object yet.
const Monitors = `apiVersion: monitoring.coreos.com/v1
kind: PodMonitor
metadata:
  name: proxkube-traefik
  namespace: monitoring
  labels:
    release: kube-prometheus-stack
spec:
  namespaceSelector:
    matchNames: [traefik]
  selector:
    matchLabels:
      app.kubernetes.io/name: traefik
  podMetricsEndpoints:
  - port: metrics
---
apiVersion: monitoring.coreos.com/v1
kind: PodMonitor
metadata:
  name: proxkube-longhorn
  namespace: monitoring
  labels:
    release: kube-prometheus-stack
spec:
  namespaceSelector:
    matchNames: [longhorn-system]
  selector:
    matchLabels:
      app: longhorn-manager
  podMetricsEndpoints:
  - port: manager
---
apiVersion: monitoring.coreos.com/v1
kind: PodMonitor
metadata:
  name: proxkube-cert-manager
  namespace: monitoring
  labels:
    release: kube-prometheus-stack
spec:
  namespaceSelector:
    matchNames: [cert-manager]
  selector:
    matchLabels:
      app.kubernetes.io/component: controller
      app.kubernetes.io/instance: cert-manager
  podMetricsEndpoints:
  - port: http-metrics
    honorLabels: true
`
