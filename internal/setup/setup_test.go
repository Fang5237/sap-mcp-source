package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/pelletier/go-toml/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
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

func TestResolveArch(t *testing.T) {
	for _, tc := range []struct {
		files []string
		want  string
	}{
		{nil, ""},
		{[]string{"missing"}, ""},
		{[]string{"missing", "32", "32"}, "386"},
		{[]string{"64", "missing"}, "amd64"},
		{[]string{"64", "32"}, ""},
		{[]string{"32", "missing", "64"}, ""},
	} {
		got := resolveArch(tc.files, func(file string) string {
			return map[string]string{"32": "386", "64": "amd64"}[file]
		})
		if got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.files, got, tc.want)
		}
	}
}

func TestDiskFullBeforePublication(t *testing.T) {
	for _, failAt := range []string{"program", "codex", "workbuddy", "claude", "state"} {
		t.Run(failAt, func(t *testing.T) {
			env := sandbox(t)
			changes := []change{{"program", filepath.Join(env.Root, "versions", "new.exe"), nil, []byte("new")}}
			for _, client := range Clients {
				path := env.Files[client]
				before, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				changes = append(changes, change{client, path, before, []byte("updated")})
			}
			state := filepath.Join(env.Root, "state.json")
			if err := write(state, []byte("{}")); err != nil {
				t.Fatal(err)
			}
			changes = append(changes, change{"state", state, []byte("{}"), []byte("new state")})
			prepared := 0
			err := transactWith(env.Root, changes, func(path string, data []byte) (string, error) {
				ch := changes[prepared]
				if path != ch.path || !bytes.Equal(data, ch.after) {
					t.Fatal("unexpected staging order or content")
				}
				if ch.client == failAt {
					return stageWith(path, data, func(f *os.File, b []byte) (int, error) {
						n, err := f.Write(b[:len(b)/2])
						if err != nil {
							return n, err
						}
						return n, &os.PathError{Op: "write", Path: path, Err: windows.ERROR_DISK_FULL}
					})
				}
				prepared++
				return stage(path, data)
			}, func(change, string) error {
				t.Fatal("published before all writes completed")
				return nil
			})
			if !errors.Is(err, windows.ERROR_DISK_FULL) || !strings.Contains(MaintenanceMessage(err), "磁盘空间不足") || strings.Contains(MaintenanceMessage(err), env.Root) {
				t.Fatal(err)
			}
			for _, ch := range changes {
				got, err := read(ch.path)
				if err != nil || (got == nil) != (ch.before == nil) || !bytes.Equal(got, ch.before) {
					t.Fatal("unexpected live file change", ch.client, err)
				}
			}
			assertNoStagedFiles(t, filepath.Dir(env.Root))
		})
	}
}

func assertNoStagedFiles(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(entry.Name(), ".sap-new-") {
			t.Errorf("staging file left behind: %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStagingCleanupFailure(t *testing.T) {
	dir := t.TempDir()
	changes := []change{{"codex", filepath.Join(dir, "config"), nil, []byte("data")}, {"state", filepath.Join(dir, "state"), nil, []byte("{}")}}
	err := transactWith(dir, changes, func(path string, data []byte) (string, error) {
		if path == changes[1].path {
			return "", windows.ERROR_DISK_FULL
		}
		tmp, err := stage(path, data)
		if err != nil {
			return "", err
		}
		name, err := nativePath(tmp)
		if err != nil {
			t.Fatal(err)
		}
		h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { windows.CloseHandle(h) })
		return tmp, nil
	}, change.commit)
	if !errors.Is(err, windows.ERROR_DISK_FULL) || !errors.Is(err, cleanupFailed) || MaintenanceMessage(err) != cleanupFailed.Error() || exists(changes[0].path) {
		t.Fatal(err)
	}
}

func TestMaintenanceFailures(t *testing.T) {
	for _, tc := range []struct {
		cause       error
		want        string
		failRestore bool
	}{
		{windows.ERROR_DISK_FULL, "磁盘空间不足", false},
		{windows.ERROR_HANDLE_DISK_FULL, "磁盘空间不足", false},
		{windows.ERROR_ACCESS_DENIED, "目录权限", false},
		{windows.ERROR_WRITE_PROTECT, "目录权限", false},
		{windows.ERROR_SHARING_VIOLATION, "文件正在使用", false},
		{windows.ERROR_DISK_FULL, "停止操作", true},
	} {
		t.Run(tc.want, func(t *testing.T) {
			env := sandbox(t)
			path := env.Files["codex"]
			old, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			exe := filepath.Join(env.Root, "program.exe")
			state := filepath.Join(env.Root, "state.json")
			changes := []change{{"program", exe, nil, []byte("service")}, {"codex", path, old, []byte("updated")}, {"state", state, nil, []byte("{}")}}
			err = transactWith(env.Root, changes, stage, func(c change, tmp string) error {
				if c.client == "state" {
					return &os.PathError{Op: "write", Path: state, Err: tc.cause}
				}
				if tc.failRestore && c.client == "codex" && bytes.Equal(c.after, old) {
					return windows.ERROR_ACCESS_DENIED
				}
				return c.commit(tmp)
			})
			if !errors.Is(err, tc.cause) || !strings.Contains(MaintenanceMessage(err), tc.want) || errors.Is(err, restoreFailed) != tc.failRestore {
				t.Fatal(err)
			}
			assertNoStagedFiles(t, filepath.Dir(env.Root))
			got, err := os.ReadFile(path)
			if err != nil || exists(state) || exists(exe) != tc.failRestore {
				t.Fatal("unexpected file state", err)
			}
			if tc.failRestore {
				if string(got) != "updated" {
					t.Fatal("unexpected config")
				}
			} else if !bytes.Equal(old, got) {
				t.Fatal("original config lost")
			}
		})
	}
}

func TestProgramPathLimit(t *testing.T) {
	path := strings.Repeat("财", 257) + "📁"
	if !launchablePath(path) || launchablePath(path+"a") {
		t.Fatal("MAX_PATH must count UTF-16 units and terminator")
	}
}

func TestLockedConfigRollsBackUpgrade(t *testing.T) {
	env := sandbox(t)
	source := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(source, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := env.Apply("install", Clients, source)
	if err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for _, path := range []string{env.Files["codex"], env.Files["workbuddy"], env.Files["claude"], first, filepath.Join(env.Root, "state.json")} {
		before[path], err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(source, []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	locked, err := nativePath(env.Files["claude"])
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(locked, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if _, err = env.Apply("install", Clients, source); err == nil || !strings.Contains(err.Error(), "claude:") {
		t.Fatalf("expected failed Claude commit, got %v", err)
	}
	assertNoStagedFiles(t, filepath.Dir(env.Root))
	for path, expected := range before {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, expected) {
			t.Fatal("failed to restore", path, err)
		}
	}
	binaries, err := filepath.Glob(filepath.Join(env.Root, "versions", "*", "*.exe"))
	if err != nil || len(binaries) != 1 || binaries[0] != first {
		t.Fatal(binaries, err)
	}
}

func TestLongConfigPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), strings.Repeat("财务 员工路径\\", 40), "config.toml")
	for _, value := range []string{"first", "second"} {
		if err := write(path, []byte(value)); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != value {
			t.Fatal(string(got), err)
		}
	}
}

func TestAmbiguousJSON(t *testing.T) {
	for _, client := range []string{"claude", "workbuddy"} {
		entry, _ := json.Marshal(configEntry(client, "before"))
		for _, bad := range []string{
			"{\"mcpServers\":{\"other\":{}},\"mcp\\u0053ervers\":{}}",
			"{\"mcpServers\":{\"sap-gui-stable\":{},\"sap-gui-stable\":" + string(entry) + "}}",
			"{\"mcpServers\":{\"sap-gui-stable\":{\"command\":\"manual\"," + string(entry[1:]) + "}}",
		} {
			for _, target := range []string{"before", "after", ""} {
				if _, err := edit(client, []byte(bad), "before", target); err == nil {
					t.Errorf("%s accepted ambiguous %s", client, bad)
				}
			}
		}
	}
}

func TestMissingAndEmptyAreDistinct(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.json")
	if err := os.WriteFile(path, []byte{}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := (change{"claude", path, nil, []byte("{}")}).commit(""); err == nil {
		t.Fatal("overwrote newly created file")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := (change{"claude", path, []byte{}, []byte("{}")}).commit(""); err == nil {
		t.Fatal("recreated deleted file")
	}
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
	target := filepath.Join(e.Root, "versions", "test.exe")
	err := transact(e.Root, []change{{"program", target, nil, []byte("new")}, {"codex", e.Files["codex"], current, []byte("foo")}, {"claude", e.Files["claude"], []byte("stale"), []byte("bar")}})
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatal("unreferenced binary left behind", statErr)
	}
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
