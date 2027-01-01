package upgrade

import (
	"strings"
	"testing"
)

func TestKnown(t *testing.T) {
	ok := NodeInfo{Name: "w1", IP: "10.0.0.1"}
	if err := known([]NodeInfo{ok, {Name: "pi", IP: "10.0.0.2", External: true, User: "pi"}}); err != nil {
		t.Error(err)
	}
	if err := known([]NodeInfo{ok, {Name: "pi", IP: "10.0.0.2", External: true}}); err == nil || !strings.Contains(err.Error(), "label node pi") {
		t.Error(err)
	}
	if err := known([]NodeInfo{{Name: "w2", IP: "?"}}); err == nil {
		t.Error("a node without address was accepted")
	}
}
