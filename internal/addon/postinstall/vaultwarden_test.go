package postinstall

import "testing"

func TestVaultwardenTokenHash(t *testing.T) {
	h, err := argon2Hash("geheim")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := argon2Hash("geheim")
	if h == again {
		t.Error("the salt is not random")
	}
	if !argon2Matches(h, "geheim") || argon2Matches(h, "falsch") || argon2Matches("geheim", "geheim") || argon2Matches("", "") || argon2Matches(argonPrefix+"!!$x", "geheim") {
		t.Errorf("hash %s is matched wrongly", h)
	}
}
