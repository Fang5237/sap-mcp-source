package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWorkBuddyRemovedInClient(t *testing.T) {
	env := sandbox(t)
	wb := []string{"workbuddy"}
	path := env.Files["workbuddy"]
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(filepath.Dir(env.Root), "fixture")
	if err := os.WriteFile(src, []byte("v1"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Apply("install", Clients, src); err != nil {
		t.Fatal(err)
	}
	before := footprint(t, filepath.Dir(env.Root))
	if err := write(path, original); err != nil {
		t.Fatal(err)
	}
	removed := footprint(t, filepath.Dir(env.Root))
	for _, op := range []string{"uninstall", "rollback", "install"} {
		for _, names := range [][]string{Clients, {"codex"}, wb} {
			if op == "install" && reflect.DeepEqual(names, wb) {
				continue
			}
			if _, err := env.Apply(op, names, src); err == nil {
				t.Fatal(op, names)
			}
		}
	}
	if env.Status(wb) == nil || !reflect.DeepEqual(removed, footprint(t, filepath.Dir(env.Root))) {
		t.Fatal("missing entry accepted or modified")
	}
	if _, err := env.Apply("install", wb, src); err != nil {
		t.Fatal(err)
	}
	after := footprint(t, filepath.Dir(env.Root))
	for file, sum := range before {
		if after[file] != sum {
			t.Fatal(file)
		}
	}
	if err := write(path, original); err != nil {
		t.Fatal(err)
	}
	if err := write(src, []byte("v2")); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Apply("install", wb, src); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Apply("rollback", wb, src); err != nil {
		t.Fatal(err)
	}
	if err := env.Status(Clients); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Apply("uninstall", wb, src); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("other settings changed", err)
	}
}

func TestWorkBuddyRepairConflicts(t *testing.T) {
	env := sandbox(t)
	src := filepath.Join(filepath.Dir(env.Root), "fixture")
	if err := os.WriteFile(src, []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Apply("install", Clients, src); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"", "{", "{}", `{"mcpServers":null}`, `{"mcpServers":{},"mcpServers":{}}`, `{"mcpServers":{"sap-gui-stable":null}}`, `{"mcpServers":{"SAP-GUI-STABLE":{}}}`, `{"mcpServers":{"sap-gui-stable":{"command":"other"}}}`} {
		if err := write(env.Files["workbuddy"], []byte(raw)); err != nil {
			t.Fatal(err)
		}
		assertStopped(t, env, src)
		if _, err := env.Apply("install", []string{"workbuddy"}, src); err == nil {
			t.Fatal(raw)
		}
	}
}
