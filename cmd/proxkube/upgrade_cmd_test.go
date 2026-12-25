package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestChecksJSON(t *testing.T) {
	out := captureStdout(t, func() {
		if err := printChecks([]hSection{{title: "Nodes", summary: "1/2", items: []hItem{{label: "cp-1", tag: "control-plane", status: hOK}, {label: "w-1", value: "NotReady", status: hFail, sub: true}, {label: "x", status: hInfo}}}, {title: "Empty"}}, nil); err != nil {
			t.Error(err)
		}
	})
	var got []checkSection
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Items[0].Label != "cp-1 (control-plane)" || got[0].Items[1].Status != "fail" || !got[0].Items[1].Detail || got[0].Items[2].Status != "info" || got[1].Items == nil {
		t.Errorf("%+v", got)
	}
}

// None of these may reach the cluster.
func TestCommandsRefuseIncompleteCalls(t *testing.T) {
	cfg := core.Config{KubeconfigPath: "/nonexistent"}
	for _, args := range []string{"upgrade", "upgrade --to v1.38.0", "gitops rollback", "gitops rollback app", "gitops rollback app --id x", "gitops history", "gitops values gitea --save -", "etcd-snap delete"} {
		a := strings.Fields(args)
		if err := cmdRegistry[a[0]].run(cfg, "", a); err == nil {
			t.Errorf("%q was accepted", args)
		}
	}
}
