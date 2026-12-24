// Package list provides helpers for parsing cluster inventory summary files.
package list

import (
	"bufio"
	"os"
	"strings"
)

// ExtractInventorySummary reads a cluster inventory YAML file and returns a
// slice of human-readable summary lines (kubernetes_version, cp_ips, etc.).
func ExtractInventorySummary(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	out := make([]string, 0, 4)
	cpIPs := make([]string, 0, 3)
	workerIPs := make([]string, 0, 4)
	section := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		raw := sc.Text()
		line := strings.TrimSpace(raw)
		switch line {
		case "control_planes:":
			section = "cp"
			continue
		case "workers:":
			section = "worker"
			continue
		case "":
			section = ""
		}
		if strings.HasPrefix(line, "kubernetes_version:") ||
			strings.HasPrefix(line, "cp_ips:") ||
			strings.HasPrefix(line, "worker_ips:") {
			out = append(out, line)
			continue
		}
		if strings.HasPrefix(line, "ip:") {
			ip := strings.TrimSpace(strings.TrimPrefix(line, "ip:"))
			switch section {
			case "cp":
				cpIPs = append(cpIPs, ip)
			case "worker":
				workerIPs = append(workerIPs, ip)
			}
		}
	}
	if !ContainsPrefix(out, "cp_ips:") && len(cpIPs) > 0 {
		out = append(out, "cp_ips: ["+strings.Join(cpIPs, ", ")+"]")
	}
	if !ContainsPrefix(out, "worker_ips:") && len(workerIPs) > 0 {
		out = append(out, "worker_ips: ["+strings.Join(workerIPs, ", ")+"]")
	}
	return out, sc.Err()
}

// ContainsPrefix reports whether any element of lines has the given prefix.
func ContainsPrefix(lines []string, prefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}
