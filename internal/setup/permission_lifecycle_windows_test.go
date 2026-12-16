package setup_test

import (
	"bytes"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"sap-gui-stable/internal/permissions"
	"sap-gui-stable/internal/setup"
	"testing"
)

func TestPermissionLifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("USERPROFILE", dir)
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude"))
	env, e := setup.User()
	if e != nil {
		t.Fatal(e)
	}
	src := filepath.Join(dir, "demo.exe")
	write := func(p string, b []byte) {
		t.Helper()
		if e := os.WriteFile(p, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(src, []byte("first"))
	if _, e = env.Apply("install", setup.Clients, src); e != nil {
		t.Fatal(e)
	}
	snapshots := func() []*permissions.Snapshot {
		t.Helper()
		var list []*permissions.Snapshot
		for _, c := range setup.Clients {
			s, e := permissions.Load(c)
			if e != nil || !s.Installed {
				t.Fatal(c, e)
			}
			list = append(list, s)
		}
		return list
	}
	initial := snapshots()
	original := map[string][]byte{}
	for _, s := range initial {
		if s.Client == "claude" {
			write(s.Path, []byte(`{"language":"zh-CN"}`))
		}
		original[s.Client], _ = os.ReadFile(s.Path)
	}
	initial = snapshots()
	const tool = "sap_send_key"
	changes := map[string]permissions.Mode{tool: permissions.Ask}
	// Deny replacement of the last target after staging. All earlier clients
	// and the restore metadata must return to their original states.
	var ordered []*permissions.Snapshot
	for _, client := range []string{"codex", "workbuddy", "claude"} {
		for _, snapshot := range initial {
			if snapshot.Client == client {
				ordered = append(ordered, snapshot)
			}
		}
	}
	path, err := windows.UTF16PtrFromString(ordered[2].Path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = permissions.Apply(ordered, changes)
	windows.CloseHandle(handle)
	if err == nil {
		t.Fatal("locked target accepted")
	}
	for _, snapshot := range ordered {
		raw, err := os.ReadFile(snapshot.Path)
		if !bytes.Equal(raw, original[snapshot.Client]) || (original[snapshot.Client] == nil && !os.IsNotExist(err)) {
			t.Fatal("partial save", snapshot.Client)
		}
		if _, err = os.Stat(filepath.Join(env.Root, "permissions", snapshot.Client+".dpapi")); !os.IsNotExist(err) {
			t.Fatal("stale recovery file")
		}
	}
	if e = permissions.Apply(initial, changes); e != nil {
		t.Fatal(e)
	}
	if permissions.Apply(initial, changes) == nil {
		t.Fatal("stale snapshot")
	}
	for _, s := range snapshots() {
		if s.Modes[tool] != permissions.Ask {
			t.Fatal(s.Client, s.Modes[tool])
		}
		if e = permissions.Restore(s.Client); e != nil {
			t.Fatal(e)
		}
		b, e := os.ReadFile(s.Path)
		if !bytes.Equal(original[s.Client], b) || original[s.Client] == nil && !os.IsNotExist(e) {
			t.Fatal("restore", s.Client, e)
		}
	}
	initial = snapshots()
	if e = permissions.Apply(initial, changes); e != nil {
		t.Fatal(e)
	}
	s, e := permissions.Load("workbuddy")
	if e != nil {
		t.Fatal(e)
	}
	write(s.Path, []byte("{}"))
	if permissions.Restore(s.Client) == nil {
		t.Fatal("overwrote external edit")
	}
	write(filepath.Join(env.Root, "permissions", "claude.dpapi"), []byte("broken"))
	if permissions.Restore("claude") == nil {
		t.Fatal("bad backup accepted")
	}
	write(src, []byte("second"))
	if _, e = env.Apply("install", setup.Clients, src); e != nil {
		t.Fatal(e)
	}
	if _, e = env.Apply("rollback", setup.Clients, ""); e != nil {
		t.Fatal(e)
	}
	c, e := permissions.Load("codex")
	if e != nil || c.Modes[tool] != permissions.Ask {
		t.Fatal("upgrade lost permission", e)
	}
}
