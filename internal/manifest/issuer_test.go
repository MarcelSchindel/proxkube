package manifest

import (
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// The setup of rented servers does not ask for an email address, the
// certificate must work without one.
func TestIssuerWithAndWithoutEmail(t *testing.T) {
	for _, email := range []string{"", "me@example.com"} {
		out, err := Render(CertManagerDNS01, CertManagerDNS01Vars{CloudflareEmail: email, CloudflareDomain: "k8s.example.com"})
		if err != nil {
			t.Fatalf("email %q: %v", email, err)
		}
		docs := strings.Split(out, "\n---\n")
		if len(docs) != 2 {
			t.Fatalf("%d issuers, want 2", len(docs))
		}
		for _, doc := range docs {
			var v struct {
				Spec struct {
					ACME struct{ Email, Server string } `json:"acme"`
				} `json:"spec"`
			}
			if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
				t.Fatal(err)
			}
			if v.Spec.ACME.Email != email || v.Spec.ACME.Server == "" {
				t.Errorf("email %q: got %+v", email, v.Spec.ACME)
			}
		}
	}
}
