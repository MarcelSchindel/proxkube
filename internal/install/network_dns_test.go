package install

import (
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestApplyDetectedNetworkDefaultsDNS(t *testing.T) {
	net := func(core.Config) (string, string, string, error) { return "10.10.10", "24", "10.10.10.1", nil }
	quiet := LineReporter(func(string) {})

	cfg := core.Config{}
	if err := ApplyDetectedNetworkDefaults(Deps{DetectHostNetwork: net}, quiet, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.CPDNS != "10.10.10.1" || cfg.LBDNS != "10.10.10.1" {
		t.Fatalf("without host DNS the gateway is used, got cp=%q lb=%q", cfg.CPDNS, cfg.LBDNS)
	}

	cfg = core.Config{}
	deps := Deps{DetectHostNetwork: net, DetectHostDNS: func(core.Config) string { return "1.1.1.1" }}
	if err := ApplyDetectedNetworkDefaults(deps, quiet, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.CPDNS != "1.1.1.1" || cfg.WorkerDNS != "1.1.1.1" || cfg.LBDNS != "1.1.1.1" || cfg.CPGateway != "10.10.10.1" {
		t.Fatalf("host resolver should be used for DNS, gateway kept: %+v", cfg)
	}
}
