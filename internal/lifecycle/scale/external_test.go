package scale

import "testing"

func TestValidateExternalNode(t *testing.T) {
	ok := ExternalNode{Name: "minipc-1", IP: "10.10.1.50", User: "marcel"}
	if err := ValidateExternalNode(ok); err != nil {
		t.Fatalf("valid node rejected: %v", err)
	}
	for _, bad := range []ExternalNode{
		{Name: "MiniPC", IP: "10.10.1.50", User: "u"},
		{Name: "pc", IP: "10.0.0.1; rm -rf /", User: "u"},
		{Name: "pc", IP: "10.0.0.1", User: ""},
	} {
		if err := ValidateExternalNode(bad); err == nil {
			t.Errorf("%+v should be rejected", bad)
		}
	}
}

func TestOSSupported(t *testing.T) {
	if !osSupported("NAME=\"Ubuntu\"\nID=ubuntu\n") || !osSupported("ID=raspbian\nID_LIKE=debian\n") {
		t.Error("ubuntu and debian-like should be supported")
	}
	if osSupported("ID=fedora\n") {
		t.Error("fedora is not supported")
	}
}
