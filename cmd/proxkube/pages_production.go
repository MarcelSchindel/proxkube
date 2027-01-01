package main

import (
	"net/netip"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_production.go – the template for a cluster to rely on (production.go).

// productionParts says in plain words what the template brings.
var productionParts = []string{
	"Secrets are encrypted in etcd and in every cluster backup",
	"The API server keeps a log of who changed what",
	"Pods cannot take over a node, in every namespace of an app",
	"Network: apps do not reach each other, traffic between the nodes is encrypted",
	"Nodes: SSH only with a key, security updates by themselves, strict kernel settings",
	"Kyverno checks the rules, Falco reports attacks, Prometheus and Grafana watch everything",
	"A cluster backup every night and maintenance every Sunday",
}

var openProduction = report("Production template", "Asking the servers …", func(cfg runtimeConfig, path string) (reportData, error) {
	p, err := gatherProduction(cfg, path, "")
	if err != nil {
		return reportData{}, err
	}
	r := reportData{sub: "Hardened, monitored and backed up", draw: func(w int) []string { return drawProduction(p, w) }}
	if !p.Installed && len(p.Problems) == 0 {
		r.keys = append(r.keys, rowAction{key: "s", label: "write this into the configuration", do: func() tea.Cmd { return productionSave(p) }})
	}
	if p.Saved {
		r.keys = append(r.keys, rowAction{key: "i", label: "set up everything", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Set up everything", args: []string{"production", "up"}, ask: "Installs the cluster and all add-ons of the template. That takes 30 to 60 minutes. What is there already is skipped."})
		}})
	}
	return r, nil
})

func drawProduction(p productionPlan, w int) []string {
	var out, parts []string
	for _, l := range productionParts {
		for i, t := range ui.Wrap(l, w-10) {
			mark := ui.Dot(ui.OK)
			if i > 0 {
				mark = " "
			}
			parts = append(parts, mark+"  "+ui.Raw(ui.Text, t))
		}
	}
	if p.HA {
		parts = append(parts, ui.Dot(ui.OK)+"  "+ui.C(ui.Text, "Any one server may fail, the apps go on"))
	}
	notes := func(list []string, st ui.State) {
		for _, l := range list {
			for i, t := range ui.Wrap(l, w-4) {
				mark := ui.Dot(st)
				if i > 0 {
					mark = " "
				}
				out = append(out, mark+"  "+ui.Raw(ui.Text, t))
			}
		}
	}
	out = append(out, ui.Card(w, "What you get", strings.Join(parts, "\n")), "")
	switch {
	case p.Installed && p.Saved:
		out = append(out, ui.C(ui.Dim, "This cluster uses the template. “Set up everything” adds what is missing."), "")
	case p.Installed:
		notes([]string{"This cluster is installed already. Encryption, network and the number of control planes are decided at the installation, so the template is for a new one"}, ui.Warn)
	case p.Saved:
		out = append(out, ui.C(ui.Dim, "The configuration uses the template. Next: set up everything."), "")
	}
	notes(p.Problems, ui.Bad)
	notes(p.Missing, ui.Warn)
	return out
}

func productionSave(p productionPlan) tea.Cmd {
	next := "Next: set up everything"
	if p.Addresses == 0 {
		return openJob(jobSpec{title: "Use the template", args: []string{"production", "setup"}, reload: true, done: next})
	}
	check := func(s string) string {
		if a, err := netip.ParseAddr(s); err != nil || !a.Is4() {
			return "That is not an address"
		}
		return ""
	}
	return open("production-save", form("Use the template", "For the next installation",
		"The cluster, its load balancers and its nodes need free addresses in a row. The suggested ones did not answer, but a device that is off does not answer either.", "Save",
		[]field{{label: "First address", note: strconv.Itoa(p.Addresses) + " free ones in a row", value: p.FirstIP, need: true, check: check}},
		func(v []string) tea.Cmd {
			return openJob(jobSpec{title: "Use the template", args: []string{"production", "setup", "--first-ip", v[0]}, reload: true, done: next})
		}))
}
