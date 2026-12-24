package postinstall

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestHtpasswdBcrypt(t *testing.T) {
	line, err := htpasswd("admin", "S3cr3t!äöü")
	if err != nil {
		t.Fatal(err)
	}
	user, hash, ok := strings.Cut(line, ":")
	if !ok || user != "admin" || !strings.HasPrefix(hash, "$2") {
		t.Fatalf("unexpected htpasswd line %q", line)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte("S3cr3t!äöü")); err != nil {
		t.Fatalf("hash does not verify: %v", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("wrong")) == nil {
		t.Fatal("wrong password verified")
	}
}
