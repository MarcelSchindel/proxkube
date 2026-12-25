package mobile

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// PROXMOX_API_URL carries no path; Proxmox answers "500 no such file" to a
// request without /api2/json.
func TestPVEUsesTheAPIPath(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json/cluster/resources" || r.Header.Get("Authorization") != "PVEAPIToken=u@pve!app=x" {
			http.Error(w, "no such file '"+r.URL.Path+"'", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, `{"data":[{"type":"node","node":"pve"}]}`)
	}))
	defer srv.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	for _, u := range []string{srv.URL, srv.URL + "/", srv.URL + "/api2/json", srv.URL + "/api2/json/"} {
		p, err := newPVE(u, "u@pve!app=x", ca)
		if err != nil {
			t.Fatal(err)
		}
		var res []struct{ Node string }
		if err := p.get(context.Background(), "/cluster/resources", &res); err != nil || len(res) != 1 || res[0].Node != "pve" {
			t.Errorf("%s: %v, %v", u, res, err)
		}
	}
}
