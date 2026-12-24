package install

import (
	"strings"
	"testing"
)

func TestRedactKubeadmSecrets(t *testing.T) {
	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	hash := "sha256:90126cb9c484740b40b4d223aae9602ce47cdcc681b778c4591ac72f5b058bbf"
	cases := map[string]string{
		"[bootstrap-token] Using token: abcdef.0123456789abcdef": "Using token: <token>",
		key: "<certificate-key>",
		"\t--control-plane --certificate-key " + key:                        "--certificate-key <certificate-key>",
		"kubeadm join 10.10.10.192:6443 --token abcdef.0123456789abcdef \\": "--token <token>",
	}
	for in, want := range cases {
		got := RedactKubeadmSecrets(in)
		if !strings.Contains(got, want) || strings.Contains(got, "iwna14") || strings.Contains(got, key) {
			t.Errorf("RedactKubeadmSecrets(%q) = %q, want it to contain %q", in, got, want)
		}
	}
	if got := RedactKubeadmSecrets("\t--discovery-token-ca-cert-hash " + hash); !strings.Contains(got, hash) {
		t.Errorf("discovery hash must stay readable, got %q", got)
	}
	if got := RedactKubeadmSecrets("[certs] Generating \"ca\" certificate and key"); got != "[certs] Generating \"ca\" certificate and key" {
		t.Errorf("unrelated line changed: %q", got)
	}
}
