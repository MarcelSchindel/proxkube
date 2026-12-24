package postinstall

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestMonitoringValuesProfiles(t *testing.T) {
	base := map[string]string{"MONITORING_GRAFANA_PASSWORD": "pw"}

	full := monitoringValuesYAML(core.Config{RawEnv: base})
	if !strings.Contains(full, "alertmanager:\n  enabled: true") || !strings.Contains(full, "retention: 7d") {
		t.Errorf("standard profile should keep alertmanager and 7d retention:\n%s", full)
	}

	smallEnv := map[string]string{"MONITORING_GRAFANA_PASSWORD": "pw", "MONITORING_PROFILE": "Small"}
	small := monitoringValuesYAML(core.Config{RawEnv: smallEnv})
	for _, want := range []string{"alertmanager:\n  enabled: false", "retention: 2d", "retentionSize: 1GB", "limits: {memory: 600Mi}"} {
		if !strings.Contains(small, want) {
			t.Errorf("small profile missing %q:\n%s", want, small)
		}
	}
	if !MonitoringSmall(core.Config{RawEnv: smallEnv}) || MonitoringSmall(core.Config{RawEnv: base}) {
		t.Error("MonitoringSmall should follow MONITORING_PROFILE")
	}
}
