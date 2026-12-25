package main

// doctor.go — thin shim over internal/observability/doctor.
// All logic lives in the internal package; this file re-exports the minimum
// surface needed by cmd/proxkube (doctor_ui.go, main.go).

import (
	doc "github.com/MarcelSchindel/proxkube/internal/observability/doctor"

	"github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/observability/cost"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// ── data type (kept local so doctor_ui.go compiles unchanged) ─────────────────

type doctorData struct {
	clusterName string
	sections    []hSection
	passCount   int
	warnCount   int
	failCount   int
}

// ── deps wiring ───────────────────────────────────────────────────────────────

func doctorDeps() doc.Deps {
	return doc.Deps{
		NewProxmoxClient:   proxmox.New,
		ParseDiskSizeBytes: install.ParseDiskSizeBytes,
		FmtBytes:           cost.FmtBytes,
	}
}

// ── status mapping ────────────────────────────────────────────────────────────

func docStatusToH(s doc.Status) hStatus {
	switch s {
	case doc.OK:
		return hOK
	case doc.Warn:
		return hWarn
	case doc.Fail:
		return hFail
	default:
		return hInfo
	}
}

// ── conversion ────────────────────────────────────────────────────────────────

func docSectionsToH(list []doc.Section) []hSection {
	sections := make([]hSection, 0, len(list))
	for _, s := range list {
		items := make([]hItem, 0, len(s.Items))
		for _, it := range s.Items {
			items = append(items, hItem{
				label:  it.Label,
				value:  it.Value,
				status: docStatusToH(it.Status),
				bar:    it.Bar,
			})
		}
		sections = append(sections, hSection{
			title:   s.Title,
			items:   items,
			summary: s.Summary,
		})
	}
	return sections
}

func docDataToLocal(d doc.Data) doctorData {
	return doctorData{
		clusterName: d.ClusterName,
		sections:    docSectionsToH(d.Sections),
		passCount:   d.PassCount,
		warnCount:   d.WarnCount,
		failCount:   d.FailCount,
	}
}

// ── entry points (thin wrappers) ──────────────────────────────────────────────

func gatherDoctorData(cfg runtimeConfig) (doctorData, error) {
	d, err := doc.Gather(cfg, doctorDeps())
	return docDataToLocal(d), err
}

func runDoctorCLI(cfg runtimeConfig) error {
	return doc.RunCLI(cfg, doctorDeps())
}
