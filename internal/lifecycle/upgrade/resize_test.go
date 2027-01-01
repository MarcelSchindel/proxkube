package upgrade

import (
	"context"
	"strings"
	"testing"
	"time"
)

type fakePower struct{ l *osLab }

func (f fakePower) SetVMConfig(_ context.Context, _ string, _ int, p map[string]string) error {
	return f.l.do("size " + p["cores"] + "/" + p["memory"])
}
func (f fakePower) ShutdownVM(context.Context, string, int, time.Duration) error {
	return f.l.do("shutdown")
}
func (f fakePower) StartVM(context.Context, string, int) error {
	f.l.boots["w1"]++
	return f.l.do("start")
}

func TestResize(t *testing.T) {
	run := func(fail string) (string, error) {
		l := &osLab{fail: fail, boots: map[string]int{}}
		err := l.pipeline().resize(fakePower{l}, ResizeVM{Node: "w1", Cores: 2, MemoryMB: 4096})
		return strings.Join(l.log, ", "), err
	}
	log, err := run("")
	if want := "copies, size 2/4096, drain w1, shutdown, start, ready w1, copies, uncordon w1"; err != nil || log != want {
		t.Errorf("%v\n got %s\nwant %s", err, log, want)
	}
	for fail, never := range map[string]string{"copies": "size", "size 2/4096": "drain", "drain w1": "shutdown"} {
		log, err := run(fail)
		if err == nil || strings.Contains(log, never) {
			t.Errorf("%s failed: %v, %s", fail, err, log)
		}
		if strings.Contains(log, "drain") && !strings.Contains(log, "uncordon w1") {
			t.Errorf("%s failed and the node stays closed: %s", fail, log)
		}
	}
}
