package main

// chart_version_oci.go — thin shim; real implementation lives in
// internal/addon/lifecycle.

import lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"

func fetchOCIChartTags(ociRef string) ([]string, error) {
	return lc.FetchOCIChartTags(ociRef)
}
