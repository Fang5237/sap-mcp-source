package main

import (
	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/update"
	"sync/atomic"
	"testing"
)

func TestAdvisory(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var pending atomic.Pointer[update.Manifest]
	pending.Store(&update.Manifest{Version: "2.1.1"})
	for _, r := range []sap.Result{{"ok": false}, {"ok": true, "partial": true}, {"ok": true, "state": "running"}} {
		advisory("codex", &pending, r)
		if pending.Load() == nil || r["update_notice"] != nil {
			t.Fatal(r)
		}
	}
	r := sap.Result{"ok": true}
	advisory("codex", &pending, r)
	if r["update_notice"] == nil || pending.Load() != nil {
		t.Fatal(r)
	}
}
