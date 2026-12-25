package proxmox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestTLSPin(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"data":[]}`)) }))
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
	for pin, ok := range map[string]bool{hex.EncodeToString(sum[:]): true, strings.Repeat("0", 64): false} {
		c, err := New(core.Config{ProxmoxAPIURL: srv.URL, ProxmoxInsecureTLS: true, RawEnv: map[string]string{"PROXMOX_API_TLS_SHA256": pin}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.ListNodes(context.Background()); (err == nil) != ok {
			t.Errorf("pin %s: err = %v", pin[:4], err)
		}
	}
}
