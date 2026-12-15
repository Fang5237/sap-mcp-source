package setup

import (
	"bytes"
	"encoding/json"
	"github.com/pelletier/go-toml/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sandbox(t *testing.T) Environment {
	dir := t.TempDir()
	env := Environment{Root: filepath.Join(dir, "示例 程序"), Files: map[string]string{}}
	for _, name := range Clients {
		p := filepath.Join(dir, name)
		env.Files[name] = p
		var b []byte
		if name == "codex" {
			b = []byte("# my settings\nmodel = \"my-model\"\n[mcp_servers.example]\ncommand = \"my-private-tool\"\n")
		} else {
			b = []byte("{\"key\":1234562459684555521,\"mcpServers\":{\"other\":{\"command\":\"my-private-tool\"}}}\n")
		}
		if e := os.WriteFile(p, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	return env
}
func TestInstallRollbackUninstall(t *testing.T) {
	env := sandbox(t)
	src := filepath.Join(t.TempDir(), "demo.exe")
	save := func(b string) {
		t.Helper()
		if e := os.WriteFile(src, []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
	}
	apply := func(cmd string) string {
		t.Helper()
		p, e := env.Apply(cmd, Clients, src)
		if e != nil {
			t.Fatal(e)
		}
		if e := env.Status(Clients); e != nil {
			t.Fatal(e)
		}
		return p
	}
	save("one")
	v1 := apply("install")
	if apply("install") != v1 {
		t.Fatal("not idempotent")
	}
	save("two")
	v2 := apply("install")
	if v2 == v1 || !exists(v1) || !exists(v2) {
		t.Fatal("versioning")
	}
	apply("rollback")
	if exists(v2) || !exists(v1) {
		t.Fatal("rollback")
	}
	for _, p := range env.Files {
		b, _ := read(p)
		if !bytes.Contains(b, []byte("my-private-tool")) || bytes.Count(b, []byte("sap-gui-stable.exe")) != 1 {
			t.Fatal("unrelated settings lost")
		}
	}
	apply("uninstall")
	apply("uninstall")
	if exists(v1) {
		t.Fatal("old binary left")
	}
	for name, p := range env.Files {
		b, _ := read(p)
		if bytes.Contains(b, []byte("sap-gui-stable")) || !bytes.Contains(b, []byte("my-private-tool")) {
			t.Fatal("uninstall error")
		}
		if name != "codex" && (!json.Valid(b) || !bytes.Contains(b, []byte("1234562459684555521"))) {
			t.Fatal("number changed")
		}
	}
	files, _ := filepath.Glob(filepath.Join(env.Root, "backups", "*", "*.dpapi"))
	if len(files) < 3 {
		t.Fatal("backups")
	}
	for _, f := range files {
		b, _ := read(f)
		if len(b) == 0 || bytes.Contains(b, []byte("my-private-tool")) {
			t.Fatal("plaintext backup")
		}
	}
}
func TestConfigFailureNoMutation(t *testing.T) {
	env := sandbox(t)
	original, _ := read(env.Files["codex"])
	src := filepath.Join(t.TempDir(), "source")
	os.WriteFile(src, []byte("v1"), 0600)
	for _, b := range []string{"{", "null", "{\"mcpServers\":{\"sap-gui-stable\":{\"command\":\"external\"}}}"} {
		os.WriteFile(env.Files["claude"], []byte(b), 0600)
		if _, e := env.Apply("install", Clients, src); e == nil {
			t.Fatal("unsafe overwrite")
		}
		after, _ := read(env.Files["codex"])
		if !bytes.Equal(original, after) {
			t.Fatal("partial changes")
		}
	}
}
func TestTransactionRestoresOnRace(t *testing.T) {
	e := sandbox(t)
	current, _ := read(e.Files["codex"])
	err := transact(e.Root, []change{{"codex", e.Files["codex"], current, []byte("foo")}, {"claude", e.Files["claude"], []byte("stale"), []byte("bar")}})
	if err == nil {
		t.Fatal("missed concurrent change")
	}
	after, _ := read(e.Files["codex"])
	if !bytes.Equal(after, current) {
		t.Fatal("rollback failed")
	}
}
func TestPathsAndEmptyFiles(t *testing.T) {
	p := "D:\\非 ASCII & other\\sap gui.exe"
	for _, name := range Clients {
		b, e := edit(name, nil, "", p)
		if e != nil {
			t.Fatal(e)
		}
		if name == "codex" {
			var doc map[string]any
			if toml.Unmarshal(b, &doc) != nil {
				t.Fatal("TOML")
			}
		} else if !json.Valid(b) {
			t.Fatal("JSON")
		}
		next, e := edit(name, b, p, p)
		if e != nil || !bytes.Equal(b, next) {
			t.Fatal("unchanged installation", name, e)
		}
		if b, e = edit(name, next, p, ""); e != nil || strings.Contains(string(b), p) {
			t.Fatal("removal", name, e)
		}
	}
}
func TestSharedVersionAndDamagedRollback(t *testing.T) {
	env := sandbox(t)
	src := filepath.Join(t.TempDir(), "source")
	install := func(content string, clients []string) string {
		t.Helper()
		if err := os.WriteFile(src, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := env.Apply("install", clients, src)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	one := install("one", Clients)
	two := install("two", Clients[:2])
	if _, err := env.Apply("rollback", Clients[:1], src); err != nil {
		t.Fatal(err)
	}
	if !exists(two) || !exists(one) {
		t.Fatal("shared executable removed")
	}
	if err := os.WriteFile(one, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if env.Status(Clients[:1]) == nil {
		t.Fatal("corruption missed")
	}
	if _, err := env.Apply("rollback", Clients[1:2], src); err == nil {
		t.Fatal("damaged version activated")
	}
	if err := env.Status(Clients[1:2]); err != nil {
		t.Fatal(err)
	}
}
func TestTOMLKeysAfterEndMarker(t *testing.T) {
	data := []byte(block("program") + "\ncustom_setting = true\n")
	for _, target := range []string{"", "upgrade", "program"} {
		if _, err := editCodex(data, "program", target); err != conflict {
			t.Fatal("unmanaged key was not protected", err)
		}
	}
}
