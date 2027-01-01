package apps

import (
	"strings"
	"testing"
)

func TestAnAppIsOnlyReachedByKnownWays(t *testing.T) {
	a := App{Name: "dns", Web: "dns", Components: []Component{{Name: "dns", Image: "x:1", Ports: []Port{{Port: 80}, {Port: 53, HostPort: 53, Protocol: "UDP"}}}}}
	out, err := Render(a, Options{})
	if err != nil || strings.Contains(out, "NetworkPolicy") {
		t.Fatal("a standard cluster stays as it is", err)
	}
	if out, err = Render(a, Options{Isolate: true}); err != nil {
		t.Fatal(err)
	}
	p := out[strings.LastIndex(out, "---\n"):]
	for _, want := range []string{"kind: NetworkPolicy", "- traefik", "port: 53", "protocol: UDP"} {
		if !strings.Contains(p, want) {
			t.Errorf("%s is missing in\n%s", want, p)
		}
	}
	if strings.Contains(p, "port: 80") {
		t.Error("the web page is open for every app")
	}
}
