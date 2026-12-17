package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestConflictBeforeNetwork(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA", "HOME", "TEMP", "TMP"} {
		t.Setenv(key, home)
	}
	wb := filepath.Join(home, ".workbuddy")
	if err := os.Mkdir(wb, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(wb, "mcp.json")
	for _, tc := range []struct{ raw, code string }{
		{`{"mcpServers":{"sap-gui-stable":{"command":"private-command"}}}`, "CONFIG_CONFLICT"},
		{`{"mcpServers":null}`, "CONFIG_INVALID"},
	} {
		if err := os.WriteFile(p, []byte(tc.raw), 0600); err != nil {
			t.Fatal(err)
		}
		out := install(context.Background(), "workbuddy", "auto")
		if out["ok"] != false || out["client"] != "workbuddy" || out["error_code"] != tc.code ||
			out["stage"] != "preflight" || out["restart_required"] != false || out["retryable"] != false {
			t.Fatal(out)
		}
		if _, err := os.Stat(filepath.Join(home, "SAPGUIStable")); !os.IsNotExist(err) {
			t.Fatal("unexpected update cache or installation")
		}
		if data, err := os.ReadFile(p); err != nil || string(data) != tc.raw {
			t.Fatal("changed configuration", err)
		}
	}
}
