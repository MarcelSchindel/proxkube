// Package grafana builds the dashboard that Grafana shows first: the whole
// cluster on one page. The dashboards of kube-prometheus-stack stay for details.
package grafana

import "encoding/json"

// File is the name under which the sidecar of Grafana stores the dashboard.
const File = "proxkube.json"

// HomePath is where Grafana finds it.
const HomePath = "/tmp/dashboards/" + File

type obj = map[string]any

// the colours of proxkube and the three of a traffic light
const (
	violet = "#7b70f0"
	green  = "#3fb984"
	orange = "#f0a040"
	red    = "#e5484d"
)

type query struct {
	expr, legend string
	table        bool // one row for each series, only the latest value
}

type step struct {
	color string
	from  any // nil: from the start
}

type builder struct {
	german bool
	panels []obj
	id     int
	y      int
}

func (b *builder) t(en, de string) string {
	if b.german {
		return de
	}
	return en
}

// add places a panel in the 24 columns of the current row.
func (b *builder) add(kind, title string, x, w, h int, p obj, queries ...query) {
	b.id++
	targets := make([]obj, len(queries))
	for i, q := range queries {
		t := obj{"refId": string(rune('A' + i)), "expr": q.expr, "legendFormat": q.legend, "datasource": datasource()}
		if q.table {
			t["format"] = "table"
		}
		if q.table || kind == "bargauge" { // only the latest value counts
			t["instant"], t["range"] = true, false
		}
		targets[i] = t
	}
	panel := obj{
		"id": b.id, "type": kind, "title": title, "datasource": datasource(), "targets": targets,
		"gridPos": obj{"x": x, "y": b.y, "w": w, "h": h},
	}
	for k, v := range p {
		panel[k] = v
	}
	b.panels = append(b.panels, panel)
}

func (b *builder) row(title string) {
	b.id++
	b.panels = append(b.panels, obj{"id": b.id, "type": "row", "title": title, "collapsed": false, "panels": []any{},
		"gridPos": obj{"x": 0, "y": b.y, "w": 24, "h": 1}})
	b.y++
}

func datasource() obj { return obj{"type": "prometheus", "uid": "prometheus"} }

func thresholds(steps ...step) obj {
	out := make([]obj, len(steps))
	for i, s := range steps {
		out[i] = obj{"color": s.color, "value": s.from}
	}
	return obj{"mode": "absolute", "steps": out}
}

// load is green, then orange from 75 % and red from 90 %.
func load() obj { return thresholds(step{green, nil}, step{orange, 0.75}, step{red, 0.9}) }

func stat(unit string, th obj) obj {
	return obj{
		"fieldConfig": obj{"defaults": obj{"unit": unit, "decimals": 0, "noValue": "–", "thresholds": th, "color": obj{"mode": "thresholds"}}, "overrides": []any{}},
		"options":     obj{"colorMode": "value", "graphMode": "area", "textMode": "value", "justifyMode": "center", "reduceOptions": obj{"calcs": []string{"lastNotNull"}}},
	}
}

func lines(unit string, limit any) obj {
	d := obj{"unit": unit, "min": 0, "noValue": "–", "color": obj{"mode": "palette-classic"},
		"custom": obj{"lineWidth": 2, "fillOpacity": 12, "gradientMode": "opacity", "showPoints": "never", "spanNulls": true, "lineInterpolation": "smooth"}}
	if limit != nil {
		d["max"] = limit
	}
	return obj{
		"fieldConfig": obj{"defaults": d, "overrides": []any{}},
		"options":     obj{"legend": obj{"displayMode": "list", "placement": "bottom"}, "tooltip": obj{"mode": "multi", "sort": "desc"}},
	}
}

func bars(unit string, limit any, th obj) obj {
	d := obj{"unit": unit, "min": 0, "noValue": "–", "thresholds": th, "color": obj{"mode": "thresholds"}}
	if limit != nil {
		d["max"] = limit
	}
	return obj{
		"fieldConfig": obj{"defaults": d, "overrides": []any{}},
		"options":     obj{"orientation": "horizontal", "namePlacement": "left", "sizing": "manual", "minVizHeight": 16, "maxVizHeight": 28, "displayMode": "gradient", "valueMode": "text", "showUnfilled": true, "reduceOptions": obj{"calcs": []string{"lastNotNull"}}},
	}
}

type column struct {
	field, title string
	props        []obj // {"id": …, "value": …}
}

// table shows only the given columns, in this order.
func table(none string, sortBy string, desc bool, cols ...column) obj {
	index, names, include, overrides := obj{}, obj{}, obj{}, []obj{}
	for i, c := range cols {
		index[c.field], names[c.field], include[c.field] = i, c.title, true
		if len(c.props) > 0 {
			overrides = append(overrides, obj{"matcher": obj{"id": "byName", "options": c.title}, "properties": c.props})
		}
	}
	fields := make([]string, len(cols))
	for i, c := range cols {
		fields[i] = c.field
	}
	return obj{
		"fieldConfig": obj{"defaults": obj{"noValue": none, "custom": obj{"align": "left"}}, "overrides": overrides},
		"options":     obj{"showHeader": true, "cellHeight": "sm", "sortBy": []obj{{"displayName": sortBy, "desc": desc}}},
		"transformations": []obj{
			{"id": "merge", "options": obj{}},
			{"id": "filterFieldsByName", "options": obj{"include": obj{"names": fields}}},
			{"id": "organize", "options": obj{"indexByName": index, "renameByName": names}},
		},
	}
}

func prop(id string, v any) obj { return obj{"id": id, "value": v} }

// colored shows the text of a cell in the colour of its threshold or mapping.
func colored() obj { return prop("custom.cellOptions", obj{"type": "color-text"}) }

func mapping(values map[string][2]string) obj {
	o := obj{}
	for from, to := range values {
		o[from] = obj{"text": to[0], "color": to[1]}
	}
	return prop("mappings", []obj{{"type": "value", "options": o}})
}

// perNode gives the series of the node exporter the name of the node instead of its address.
func perNode(expr string) string {
	return "(" + expr + ") * on(instance) group_left(nodename) max by(instance, nodename) (node_uname_info)"
}

const (
	cpuUsed  = `1 - avg by(instance) (rate(node_cpu_seconds_total{mode="idle"}[5m]))`
	memUsed  = `1 - max by(instance) (node_memory_MemAvailable_bytes) / max by(instance) (node_memory_MemTotal_bytes)`
	diskUsed = `1 - max by(instance) (node_filesystem_avail_bytes{mountpoint="/",fstype!="rootfs"}) / max by(instance) (node_filesystem_size_bytes{mountpoint="/",fstype!="rootfs"})`

	notRunning = `count((kube_deployment_status_replicas_unavailable > 0) or (kube_statefulset_replicas - kube_statefulset_status_replicas_ready > 0) or (kube_daemonset_status_number_unavailable > 0)) or vector(0)`
	warnings   = `ALERTS{alertstate="firing",severity=~"warning|critical"}`

	// "monitoring-grafana-80@kubernetes" → "monitoring-grafana"
	perApp = `label_replace(%, "app", "$1", "service", "(.+?)(-[0-9]+|-https?)?@.*")`
)

func requests(expr string) string {
	return perApp[:len("label_replace(")] + expr + perApp[len("label_replace(%"):]
}

// Dashboard is the JSON of the dashboard.
func Dashboard(german bool) (string, error) {
	b := &builder{german: german}
	b.glance()
	b.nodes()
	b.apps()
	b.storage()
	b.access()
	b.certificates()
	out, err := json.MarshalIndent(obj{
		"uid": "proxkube", "title": b.t("proxkube – the cluster at a glance", "proxkube – der Cluster auf einen Blick"),
		"tags": []string{"proxkube"}, "editable": true, "schemaVersion": 41, "version": 1,
		"refresh": "30s", "time": obj{"from": "now-6h", "to": "now"}, "timezone": "browser",
		"graphTooltip": 1, "panels": b.panels, "templating": obj{"list": []any{}}, "annotations": obj{"list": []any{}},
	}, "", " ")
	return string(out), err
}

func (b *builder) glance() {
	none := thresholds(step{green, nil}, step{red, 1})
	b.add("stat", b.t("Nodes ready", "Nodes bereit"), 0, 4, 4,
		stat("percentunit", thresholds(step{red, nil}, step{green, 1})),
		query{expr: `sum(kube_node_status_condition{condition="Ready",status="true"}) / count(kube_node_info)`})
	b.add("stat", b.t("Apps with a problem", "Apps mit Problemen"), 4, 4, 4, stat("none", none), query{expr: notRunning})
	b.add("stat", b.t("Warnings", "Warnungen"), 8, 4, 4, stat("none", thresholds(step{green, nil}, step{orange, 1})),
		query{expr: "count(" + warnings + ") or vector(0)"})
	b.add("stat", b.t("CPU of all nodes", "CPU aller Nodes"), 12, 4, 4, stat("percentunit", load()),
		query{expr: `1 - avg(rate(node_cpu_seconds_total{mode="idle"}[5m]))`})
	b.add("stat", b.t("Memory of all nodes", "RAM aller Nodes"), 16, 4, 4, stat("percentunit", load()),
		query{expr: `1 - sum(node_memory_MemAvailable_bytes) / sum(node_memory_MemTotal_bytes)`})
	b.add("stat", b.t("Certificate runs out in", "Zertifikat endet in"), 20, 4, 4,
		stat(b.t("suffix: days", "suffix: Tagen"), thresholds(step{red, nil}, step{orange, 7}, step{green, 21})),
		query{expr: `(min(certmanager_certificate_expiration_timestamp_seconds > 0) - time()) / 86400`})
	b.y += 4
}

func (b *builder) nodes() {
	b.row(b.t("Load", "Auslastung"))
	b.add("timeseries", "CPU", 0, 8, 8, lines("percentunit", 1), query{expr: perNode(cpuUsed), legend: "{{nodename}}"})
	b.add("timeseries", b.t("Memory", "RAM"), 8, 8, 8, lines("percentunit", 1), query{expr: perNode(memUsed), legend: "{{nodename}}"})
	b.add("bargauge", b.t("Disk", "Platte"), 16, 8, 8, bars("percentunit", 1, load()), query{expr: perNode(diskUsed), legend: "{{nodename}}"})
	b.y += 8
}

func (b *builder) apps() {
	plain := thresholds(step{violet, nil})
	b.row("Apps")
	b.add("bargauge", b.t("Most memory", "Meister RAM"), 0, 8, 9, bars("bytes", nil, plain),
		query{expr: `sort_desc(topk(8, sum by(namespace) (container_memory_working_set_bytes{container!="",image!=""})))`, legend: "{{namespace}}"})
	b.add("timeseries", b.t("Most CPU (cores)", "Meiste CPU (Kerne)"), 8, 8, 9, lines("none", nil),
		query{expr: `topk(6, sum by(namespace) (rate(container_cpu_usage_seconds_total{container!="",image!=""}[5m])))`, legend: "{{namespace}}"})
	b.add("table", b.t("Restarts in 24 hours", "Neustarts in 24 Stunden"), 16, 8, 9,
		table(b.t("None", "Keine"), b.t("Restarts", "Neustarts"), true,
			column{field: "namespace", title: "App"},
			column{field: "pod", title: "Pod"},
			column{field: "Value", title: b.t("Restarts", "Neustarts"), props: []obj{prop("decimals", 0), prop("custom.width", 100)}}),
		query{expr: `topk(10, round(sum by(namespace, pod) (increase(kube_pod_container_status_restarts_total[24h]))) > 0)`, table: true})
	b.y += 9
}

func (b *builder) storage() {
	b.row(b.t("Storage (Longhorn)", "Speicher (Longhorn)"))
	b.add("bargauge", b.t("Used on each node", "Belegt je Node"), 0, 8, 8, bars("percentunit", 1, load()),
		query{expr: `max by(node) (longhorn_node_storage_usage_bytes) / max by(node) (longhorn_node_storage_capacity_bytes)`, legend: "{{node}}"})
	b.add("table", b.t("Volumes and their copies", "Volumes und ihre Kopien"), 8, 16, 8,
		table(b.t("No volumes", "Keine Volumes"), b.t("Used", "Belegt"), true,
			column{field: "pvc_namespace", title: "App"},
			column{field: "pvc", title: "Volume"},
			column{field: "Value #A", title: b.t("Used", "Belegt"), props: []obj{prop("unit", "bytes"), prop("custom.width", 110)}},
			column{field: "Value #B", title: b.t("Size", "Größe"), props: []obj{prop("unit", "bytes"), prop("custom.width", 110)}},
			column{field: "state", title: b.t("Copies", "Kopien"), props: []obj{colored(), prop("custom.width", 150), mapping(map[string][2]string{
				"healthy":  {b.t("complete", "vollständig"), green},
				"degraded": {b.t("one is missing", "eine fehlt"), orange},
				"faulted":  {b.t("broken", "defekt"), red},
				"unknown":  {b.t("not in use", "nicht in Gebrauch"), "#8d86b5"},
			})}}),
		query{expr: `max by(pvc_namespace, pvc) (longhorn_volume_actual_size_bytes{pvc!=""})`, table: true},
		query{expr: `max by(pvc_namespace, pvc) (longhorn_volume_capacity_bytes{pvc!=""})`, table: true},
		query{expr: `max by(pvc_namespace, pvc, state) (longhorn_volume_robustness{pvc!=""} == 1)`, table: true})
	b.y += 8
}

func (b *builder) access() {
	b.row(b.t("Access (Traefik)", "Zugriffe (Traefik)"))
	b.add("timeseries", b.t("Requests per second", "Anfragen pro Sekunde"), 0, 14, 8, lines("reqps", nil),
		query{expr: `topk(8, sum by(app) (` + requests(`rate(traefik_service_requests_total[5m])`) + `))`, legend: "{{app}}"})
	errors := bars("none", nil, thresholds(step{green, nil}, step{orange, 1}, step{red, 50}))
	errors["fieldConfig"].(obj)["defaults"].(obj)["noValue"] = b.t("None", "Keine")
	b.add("bargauge", b.t("Errors in 24 hours (answers 5xx)", "Fehler in 24 Stunden (Antworten 5xx)"), 14, 10, 8, errors,
		query{expr: `sort_desc(topk(8, round(sum by(app) (` + requests(`increase(traefik_service_requests_total{code=~"5.."}[24h])`) + `)) > 0))`, legend: "{{app}}"})
	b.y += 8
}

func (b *builder) certificates() {
	days := b.t("Days left", "Tage übrig")
	b.row(b.t("Certificates and warnings", "Zertifikate und Warnungen"))
	b.add("table", b.t("Certificates", "Zertifikate"), 0, 10, 8,
		table(b.t("No certificates", "Keine Zertifikate"), days, false,
			column{field: "namespace", title: "App"},
			column{field: "name", title: b.t("Certificate", "Zertifikat")},
			column{field: "Value", title: days, props: []obj{colored(), prop("decimals", 0), prop("custom.width", 100),
				prop("color", obj{"mode": "thresholds"}), prop("thresholds", thresholds(step{red, nil}, step{orange, 7}, step{green, 21}))}}),
		query{expr: `(max by(namespace, name) (certmanager_certificate_expiration_timestamp_seconds > 0) - time()) / 86400`, table: true})
	b.add("table", b.t("What Prometheus warns about", "Wovor Prometheus warnt"), 10, 14, 8,
		table(b.t("Nothing, all is well", "Nichts, alles in Ordnung"), b.t("Severity", "Stufe"), false,
			column{field: "severity", title: b.t("Severity", "Stufe"), props: []obj{colored(), prop("custom.width", 110), mapping(map[string][2]string{
				"critical": {b.t("critical", "kritisch"), red},
				"warning":  {b.t("warning", "Warnung"), orange},
			})}},
			column{field: "alertname", title: b.t("Warning", "Warnung")},
			column{field: "namespace", title: "App"},
			column{field: "Value", title: b.t("Count", "Anzahl"), props: []obj{prop("custom.width", 90)}}),
		query{expr: `count by(severity, alertname, namespace) (` + warnings + `)`, table: true})
	b.y += 8
}
