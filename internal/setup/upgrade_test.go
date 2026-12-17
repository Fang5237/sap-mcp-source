package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolatedUpgrade(t *testing.T) Environment {
	t.Helper()
	root := t.TempDir()
	for _, key := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(key, filepath.Join(root, key))
	}
	env, e := User()
	if e != nil {
		t.Fatal(e)
	}
	return env
}
func upgradeFixture(t *testing.T, env Environment, names []string, version string, fail bool) error {
	t.Helper()
	u := &upgrade{binary: []byte(version), probe: func(context.Context, string, bool) (string, error) {
		if fail {
			return "", errors.New("probe failed")
		}
		return "", nil
	}}
	_, e := env.run("install", names, "", nil, u)
	return e
}
func TestUpgradeAliases(t *testing.T) {
	env := isolatedUpgrade(t)
	cfg := env.Files["workbuddy"]
	old := []byte(`{"mcpServers":{"sap-gui-stable":{"command":"custom.exe"},"py1":{"command":"C:\\venv\\python.exe","args":["-m","sap_gui_stable"],"disabled":true},"py2":{"command":"py","args":["-3","-m","sap_gui_stable"]},"old":{"command":"python","args":["sap_gui_stable/server.py"]},"keep":{"command":"python","args":["other.py","-m","sap_gui_stable"]}},"other":123456789123456789}`)
	if err := write(cfg, old); err != nil {
		t.Fatal(err)
	}
	if err := write(env.Files["claude"], old); err != nil {
		t.Fatal(err)
	}
	names := []string{"workbuddy"}
	if e := upgradeFixture(t, env, names, "old", true); e == nil || !strings.Contains(e.Error(), "probe failed") {
		t.Fatal(e)
	}
	b, _ := read(cfg)
	if !bytes.Equal(b, old) || exists(env.journal()) || exists(filepath.Join(env.Root, "state.json")) {
		t.Fatal("failed recovery")
	}
	for i := 0; i < 2; i++ {
		if err := upgradeFixture(t, env, names, "new", false); err != nil {
			t.Fatal(err)
		}
	}
	b, _ = read(cfg)
	_, entries, e := decodeServers("workbuddy", b)
	if e != nil || len(entries) != 2 || entries["keep"] == nil || !bytes.Contains(b, []byte("123456789123456789")) {
		t.Fatalf("%s %v", b, e)
	}
	other, _ := read(env.Files["claude"])
	if !bytes.Equal(old, other) {
		t.Fatal("unselected changed")
	}
}
func TestUpgradeCodexAndShared(t *testing.T) {
	env := isolatedUpgrade(t)
	if err := write(env.Files["codex"], []byte(`[mcp_servers.alias]
command="python"
args=["-m","sap_gui_stable"]
[mcp_servers.sap-gui-stable]
command="custom"
disabled_tools=["sap_click"]
[mcp_servers.sap-gui-stable.tools.sap_export]
approval_mode="prompt"
[mcp_servers.keep]
command="unrelated"
`)); err != nil {
		t.Fatal(err)
	}
	for i, names := range [][]string{{"codex", "workbuddy"}, {"codex"}, {"workbuddy"}} {
		h, _, _ := env.load()
		prev := current(h["workbuddy"])
		version := "new"
		if i == 0 {
			version = "old"
		}
		if err := upgradeFixture(t, env, names, version, false); err != nil {
			t.Fatal(err)
		}
		if i > 0 && exists(prev) != (i == 1) {
			t.Fatal("shared cleanup", i)
		}
		b, _ := read(env.Files["codex"])
		if bytes.Contains(b, []byte("alias")) || !bytes.Contains(b, []byte("sap_click")) || !bytes.Contains(b, []byte("prompt")) || !bytes.Contains(b, []byte("unrelated")) {
			t.Fatal(string(b))
		}
	}
}
func TestInterruptedUpgrade(t *testing.T) {
	env := isolatedUpgrade(t)
	path := env.Files["claude"]
	changes := []change{{"claude", path, nil, []byte("{}")}}
	if err := env.beginUpgrade(changes); err != nil {
		t.Fatal(err)
	}
	if err := write(path, []byte("external")); err != nil {
		t.Fatal(err)
	}
	if env.Recover() == nil || !exists(env.journal()) {
		t.Fatal("overwrite")
	}
	if err := write(path, changes[0].after); err != nil {
		t.Fatal(err)
	}
	if err := env.Recover(); err != nil || exists(path) || exists(env.journal()) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestUpgradePreservesExternalAndUnselected(t *testing.T) {
	env := isolatedUpgrade(t)
	external := filepath.Join(t.TempDir(), "sap-gui-stable.exe")
	if err := write(external, []byte("custom")); err != nil {
		t.Fatal(err)
	}
	entry := map[string]any{"command": external}
	data, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"sap-gui-stable": entry, "keep": entry}})
	if err := write(env.Files["workbuddy"], data); err != nil {
		t.Fatal(err)
	}
	if err := write(env.Files["claude"], []byte("broken")); err != nil {
		t.Fatal(err)
	}
	if err := upgradeFixture(t, env, []string{"workbuddy"}, "new", false); err != nil {
		t.Fatal(err)
	}
	b, _ := read(external)
	if string(b) != "custom" {
		t.Fatal("external file changed")
	}
	b, _ = read(env.Files["workbuddy"])
	_, entries, err := decodeServers("workbuddy", b)
	if err != nil || entries["keep"] == nil {
		t.Fatal("external alias removed")
	}
	if err := upgradeFixture(t, env, []string{"workbuddy", "claude"}, "newer", false); err == nil {
		t.Fatal("invalid selected config")
	}
	after, _ := read(env.Files["workbuddy"])
	if !bytes.Equal(after, b) {
		t.Fatal("partial write")
	}
}
func TestFailedUpgradeRestoresAllClients(t *testing.T) {
	env := isolatedUpgrade(t)
	if err := upgradeFixture(t, env, Clients, "old", false); err != nil {
		t.Fatal(err)
	}
	h, state, err := env.load()
	if err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for name, path := range env.Files {
		before[name], err = read(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := upgradeFixture(t, env, Clients, "new", true); err == nil {
		t.Fatal("expected failure")
	}
	_, after, err := env.load()
	if err != nil || !bytes.Equal(state, after) {
		t.Fatal("state changed")
	}
	for name, path := range env.Files {
		b, err := read(path)
		if err != nil || !bytes.Equal(before[name], b) || !intact(current(h[name])) {
			t.Fatal(name)
		}
	}
	files, err := filepath.Glob(filepath.Join(env.Root, "versions", "*", "*.exe"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
}
func TestAliasWithoutHistory(t *testing.T) {
	env := isolatedUpgrade(t)
	names := []string{"workbuddy"}
	if err := upgradeFixture(t, env, names, "old", false); err != nil {
		t.Fatal(err)
	}
	h, _, _ := env.load()
	old := current(h["workbuddy"])
	if err := os.Remove(filepath.Join(env.Root, "state.json")); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"alias": configEntry("workbuddy", old)}})
	for _, name := range []string{"claude", "workbuddy"} {
		if err := write(env.Files[name], raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := upgradeFixture(t, env, names, "new", false); err != nil || !exists(old) {
		t.Fatal("lost shared program", err)
	}
	if err := upgradeFixture(t, env, []string{"claude"}, "new", false); err != nil || exists(old) {
		t.Fatal("unreferenced program", err)
	}
}

func TestCodexUpgradeKeepsComments(t *testing.T) {
	for _, suffix := range []string{"", "[profile]\r\nlabel = 'keep'\r\n"} {
		env := isolatedUpgrade(t)
		path := env.Files["codex"]
		data := "# header\r\n[mcp_servers.legacy]\r\ncommand='python'\r\nargs=['-m','sap_gui_stable']\r\n# keep this\r\n" + suffix
		if err := write(path, []byte(data)); err != nil {
			t.Fatal(err)
		}
		if err := upgradeFixture(t, env, []string{"codex"}, "new", false); err != nil {
			t.Fatal(err)
		}
		b, err := read(path)
		if err != nil || !strings.HasPrefix(string(b), "# header\r\n# keep this\r\n"+suffix) || strings.Contains(string(b), "legacy") {
			t.Fatal(string(b), err)
		}
	}
}

func TestOrphanedManagedCodex(t *testing.T) {
	env := isolatedUpgrade(t)
	names := []string{"codex"}
	if err := upgradeFixture(t, env, names, "old", false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(env.Root, "state.json")); err != nil {
		t.Fatal(err)
	}
	if err := upgradeFixture(t, env, names, "new", false); err != nil {
		t.Fatal(err)
	}
	if err := env.Status(names); err != nil {
		t.Fatal(err)
	}
}
