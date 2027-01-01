package postinstall

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestAuthentikTokenIsNotTheSecretKey(t *testing.T) {
	for _, env := range []map[string]string{{"AUTHENTIK_STORAGE_CLASS": "x"}, {"AUTHENTIK_STORAGE_CLASS": "x", "AUTHENTIK_SECRET_KEY": "same", "AUTHENTIK_BOOTSTRAP_TOKEN": "same"}} {
		got := map[string]string{}
		for _, a := range authentikSetArgs(nil, core.Config{RawEnv: env, KubeconfigPath: "/does/not/exist"}) {
			if k, v, ok := strings.Cut(a, "="); ok {
				got[k] = v
			}
		}
		key, token := got["authentik.secret_key"], got["authentik.bootstrap_token"]
		if key == "" || token == "" || key == token {
			t.Errorf("%v: key %q, token %q", env, key, token)
		}
	}
}
