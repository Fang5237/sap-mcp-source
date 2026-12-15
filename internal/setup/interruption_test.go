package setup

import (
	"context"
	"crypto/sha256"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func footprint(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	files := map[string][32]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		files[p] = sha256.Sum256(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
func assertStopped(t *testing.T, env Environment, source string) {
	t.Helper()
	before := footprint(t, filepath.Dir(env.Root))
	if env.CheckMaintenance() == nil || env.Status(Clients) == nil {
		t.Fatal("accepted inconsistent installation")
	}
	check := env.checkClients(context.Background(), Clients, false, func(context.Context, string, bool) (string, error) { return "ok", nil })
	for _, msg := range []string{env.Summary(), check, env.SupportPreview().Text()} {
		if !strings.Contains(msg, stopAdvice) || strings.Contains(msg, "安装 / 修复") || strings.Contains(msg, "my-private-tool") {
			t.Fatal(msg)
		}
	}
	for _, op := range []string{"install", "rollback", "uninstall"} {
		for _, names := range [][]string{Clients, Clients[2:]} {
			if _, err := env.Apply(op, names, source); err == nil || !strings.Contains(MaintenanceMessage(err), stopAdvice) {
				t.Fatalf("%s %v", op, err)
			}
		}
	}
	if !reflect.DeepEqual(before, footprint(t, filepath.Dir(env.Root))) {
		t.Fatal("maintenance changed files")
	}
}

// Exit immediately after a real replacement, bypassing deferred cleanup
// and rollback without exposing a crash flag in the shipped installer.
func TestInterruptedPublication(t *testing.T) {
	if dir := os.Getenv("SAP_TEST_CRASH_DIR"); dir != "" {
		env := Environment{Root: filepath.Join(dir, "示例 程序"), Files: map[string]string{}}
		for _, n := range Clients {
			env.Files[n] = filepath.Join(dir, n)
		}
		_, err := env.apply(os.Getenv("SAP_TEST_ACTION"), Clients, filepath.Join(dir, "fixture"), func(root string, changes []change) error {
			return transactWith(root, changes, stage, func(ch change, tmp string) error {
				if err := ch.commit(tmp); err != nil {
					return err
				}
				if ch.client == os.Getenv("SAP_TEST_AFTER") {
					os.Exit(73)
				}
				return nil
			})
		})
		t.Fatalf("did not reach interruption: %v", err)
	}
	for _, op := range []string{"first", "upgrade", "rollback", "uninstall"} {
		steps := []string{"codex", "workbuddy", "claude", "state"}
		if op == "first" || op == "upgrade" {
			steps = append([]string{"program"}, steps...)
		}
		for _, step := range steps {
			t.Run(op+"/"+step, func(t *testing.T) {
				env := sandbox(t)
				dir := filepath.Dir(env.Root)
				src := filepath.Join(dir, "fixture")
				install := func(v string) {
					if err := os.WriteFile(src, []byte(v), 0600); err != nil {
						t.Fatal(err)
					}
					if _, err := env.Apply("install", Clients, src); err != nil {
						t.Fatal(err)
					}
				}
				if op != "first" {
					install("one")
				}
				if op == "rollback" {
					install("two")
				}
				if err := os.WriteFile(src, []byte("next"), 0600); err != nil {
					t.Fatal(err)
				}
				action := op
				if action == "first" || action == "upgrade" {
					action = "install"
				}
				cmd := exec.Command(os.Args[0], "-test.run=^TestInterruptedPublication$")
				cmd.Env = append(os.Environ(), "SAP_TEST_CRASH_DIR="+dir, "SAP_TEST_ACTION="+action, "SAP_TEST_AFTER="+step)
				out, err := cmd.CombinedOutput()
				if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 73 {
					t.Fatalf("child %v %s", err, out)
				}
				if step == "program" {
					install("next")
				}
				if step == "state" || step == "program" {
					if err := env.Status(Clients); err != nil {
						t.Fatal(err)
					}
					return
				}
				assertStopped(t, env, src)
			})
		}
	}
}
func TestDamagedHistory(t *testing.T) {
	for _, raw := range []string{"", "{", "null", `{"claude":null}`, `{"codex":[]}`} {
		env := sandbox(t)
		if err := write(filepath.Join(env.Root, "state.json"), []byte(raw)); err != nil {
			t.Fatal(err)
		}
		assertStopped(t, env, "unused")
	}
}
