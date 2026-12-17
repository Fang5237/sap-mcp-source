package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"

	"sap-gui-stable/internal/sap"
)

var previousService = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "sap-previous-service-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	exe := filepath.Join(dir, "service.exe")
	build := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", exe, "../../cmd/sap-gui-stable")
	build.Env = append(os.Environ(), "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, out)
	}
	return os.ReadFile(exe)
})

func recordedWorkBuddy(t *testing.T) (Environment, string, []byte) {
	t.Helper()
	env := sandbox(t)
	data, err := previousService()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	path := filepath.Join(env.Root, "versions", fmt.Sprintf("2.0.5-%x", sum[:8]), sap.Name+".exe")
	if err := write(path, data); err != nil {
		t.Fatal(err)
	}
	h := history{"workbuddy": {path}}
	raw, _ := json.Marshal(h)
	if err := write(filepath.Join(env.Root, "state.json"), raw); err != nil {
		t.Fatal(err)
	}
	return env, path, data
}

func requireInstallCode(t *testing.T, err error, code string) {
	t.Helper()
	var detail *InstallationError
	if !errors.As(err, &detail) || detail.Code != code {
		t.Fatalf("wanted %s, got %v", code, err)
	}
}

func TestPreflightFirstInstallAndConflicts(t *testing.T) {
	for _, name := range Clients {
		t.Run(name, func(t *testing.T) {
			env := sandbox(t)
			before := footprint(t, filepath.Dir(env.Root))
			state, err := env.Preflight(name)
			if err != nil || state.Status != "not_installed" || state.Repairable || state.Version != "" {
				t.Fatal(state, err)
			}
			if !reflect.DeepEqual(before, footprint(t, filepath.Dir(env.Root))) {
				t.Fatal("read-only preflight changed files")
			}
		})
	}
	for _, raw := range []string{
		`{"mcpServers":{"sap-gui-stable":{"command":"other"}}}`,
		`{"mcpServers":{"SAP-GUI-STABLE":{}}}`,
		`{"mcpServers":{"legacy":{"command":"python","args":["-m","sap_gui_stable"]}}}`,
	} {
		env := sandbox(t)
		if err := write(env.Files["workbuddy"], []byte(raw)); err != nil {
			t.Fatal(err)
		}
		_, err := env.Preflight("workbuddy")
		requireInstallCode(t, err, "CONFIG_CONFLICT")
	}
}

func TestInitialRecoversAbsentWorkBuddy(t *testing.T) {
	for _, raw := range []string{"missing", "", " \r\n\t", "\xef\xbb\xbf{}", "{}", `{"mcpServers":{}}`, `{"keep":1234562459684555521,"mcpServers":{"other":{"command":"private-tool"}}}`} {
		t.Run(raw, func(t *testing.T) {
			env, old, binary := recordedWorkBuddy(t)
			if raw == "missing" {
				if err := os.Remove(env.Files["workbuddy"]); err != nil {
					t.Fatal(err)
				}
			} else if err := write(env.Files["workbuddy"], []byte(raw)); err != nil {
				t.Fatal(err)
			}
			before := footprint(t, filepath.Dir(env.Root))
			state, err := env.Preflight("workbuddy")
			if err != nil || state.Status != "repairable" || !state.Repairable || state.Version != "2.0.5" || state.Arch != runtime.GOARCH {
				t.Fatal(state, err)
			}
			if !reflect.DeepEqual(before, footprint(t, filepath.Dir(env.Root))) {
				t.Fatal("preflight changed files")
			}
			job := &upgrade{binary: binary, initial: true, arch: runtime.GOARCH, probe: func(context.Context, string, bool) (string, error) { return "ok", nil }}
			target, err := env.run("install", []string{"workbuddy"}, "", nil, job)
			if err != nil {
				t.Fatal(err)
			}
			h, _, err := env.load()
			if err != nil || !reflect.DeepEqual(h["workbuddy"], []string{old, target}) || !exists(old) {
				t.Fatal(h, err)
			}
			state, err = env.Preflight("workbuddy")
			if err != nil || state.Status != "installed" || state.Version != sap.Version || state.Repairable {
				t.Fatal(state, err)
			}
			for _, peer := range []string{"claude", "codex"} {
				now, err := read(env.Files[peer])
				if err != nil || sha256.Sum256(now) != before[env.Files[peer]] {
					t.Fatal("peer changed", peer, err)
				}
			}
			if raw == `{"keep":1234562459684555521,"mcpServers":{"other":{"command":"private-tool"}}}` {
				data, _ := read(env.Files["workbuddy"])
				if !bytes.Contains(data, []byte(`"keep":1234562459684555521`)) || !bytes.Contains(data, []byte(`"other":{"command":"private-tool"}`)) {
					t.Fatal("unrelated entries changed", string(data))
				}
			}
		})
	}
}

func TestInitialRecoveryRefusesConflicts(t *testing.T) {
	for _, raw := range []string{
		"{", `{"mcpServers":null}`, `{"mcpServers":{},"mcpServers":{}}`, `{"McpServers":{"sap-gui-stable":{}}}`,
		`{"mcpServers":{"sap-gui-stable":null}}`, `{"mcpServers":{"SAP-GUI-STABLE":{}}}`,
		`{"mcpServers":{"sap-gui-stable":{"command":"other"}}}`,
		`{"mcpServers":{"legacy":{"command":"python","args":["-m","sap_gui_stable"]}}}`,
	} {
		t.Run(raw, func(t *testing.T) {
			env, _, binary := recordedWorkBuddy(t)
			if err := write(env.Files["workbuddy"], []byte(raw)); err != nil {
				t.Fatal(err)
			}
			before := footprint(t, filepath.Dir(env.Root))
			if _, err := env.Preflight("workbuddy"); err == nil {
				t.Fatal("preflight accepted conflict")
			}
			job := &upgrade{binary: binary, initial: true, arch: runtime.GOARCH, probe: func(context.Context, string, bool) (string, error) {
				t.Fatal("launched conflicting installation")
				return "", nil
			}}
			if _, err := env.run("install", []string{"workbuddy"}, "", nil, job); err == nil {
				t.Fatal("conflict accepted")
			}
			if !reflect.DeepEqual(before, footprint(t, filepath.Dir(env.Root))) {
				t.Fatal("conflict changed files")
			}
		})
	}
}

func TestInitialRecoveryRollbackAndLateConflict(t *testing.T) {
	env, _, binary := recordedWorkBuddy(t)
	if err := os.Remove(env.Files["workbuddy"]); err != nil {
		t.Fatal(err)
	}
	before := footprint(t, filepath.Dir(env.Root))
	job := &upgrade{binary: binary, initial: true, arch: runtime.GOARCH, probe: func(context.Context, string, bool) (string, error) { return "", errors.New("handshake failed") }}
	if _, err := env.run("install", []string{"workbuddy"}, "", nil, job); err == nil {
		t.Fatal("failed handshake accepted")
	}
	after := footprint(t, filepath.Dir(env.Root))
	for file, hash := range before {
		if after[file] != hash {
			t.Fatal("rollback changed original", file)
		}
	}
	if exists(env.Files["workbuddy"]) || exists(env.journal()) {
		t.Fatal("rollback left live registration or pending journal")
	}
	state, err := env.Preflight("workbuddy")
	if err != nil || !state.Repairable {
		t.Fatal(state, err)
	}
	if err := write(env.Files["workbuddy"], []byte(`{"mcpServers":{"sap-gui-stable":{"command":"changed-after-preflight"}}}`)); err != nil {
		t.Fatal(err)
	}
	before = footprint(t, filepath.Dir(env.Root))
	if _, err := env.run("install", []string{"workbuddy"}, "", nil, job); err == nil {
		t.Fatal("preflight authorized a later conflict")
	}
	if !reflect.DeepEqual(before, footprint(t, filepath.Dir(env.Root))) {
		t.Fatal("late conflict changed files")
	}
}

func TestPreflightInvalidProgramAndPending(t *testing.T) {
	env, old, _ := recordedWorkBuddy(t)
	if err := os.Remove(env.Files["workbuddy"]); err != nil {
		t.Fatal(err)
	}
	if err := write(old, []byte("damaged")); err != nil {
		t.Fatal(err)
	}
	_, err := env.Preflight("workbuddy")
	requireInstallCode(t, err, "PROGRAM_INVALID")
	if err := write(env.journal(), []byte("pending")); err != nil {
		t.Fatal(err)
	}
	_, err = env.Preflight("workbuddy")
	requireInstallCode(t, err, "RECOVERY_REQUIRED")
	_, err = env.Online("workbuddy", runtime.GOARCH, []byte("new"), true)
	requireInstallCode(t, err, "RECOVERY_REQUIRED")
}

func TestRejectOtherPEWithMatchingDigest(t *testing.T) {
	env := sandbox(t)
	data, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	p := filepath.Join(env.Root, "versions", fmt.Sprintf("2.1.1-%x", hash[:8]), sap.Name+".exe")
	if err := write(p, data); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(history{"workbuddy": {p}})
	if err := write(filepath.Join(env.Root, "state.json"), raw); err != nil {
		t.Fatal(err)
	}
	_, err = env.Preflight("workbuddy")
	requireInstallCode(t, err, "PROGRAM_INVALID")
}

func TestRecoveryRejectsDowngradeAndArchitectureChange(t *testing.T) {
	for _, mode := range []string{"downgrade", "architecture"} {
		t.Run(mode, func(t *testing.T) {
			env, old, binary := recordedWorkBuddy(t)
			if err := os.Remove(env.Files["workbuddy"]); err != nil {
				t.Fatal(err)
			}
			arch, code := runtime.GOARCH, "DOWNGRADE_BLOCKED"
			if mode == "downgrade" {
				path := filepath.Join(env.Root, "versions", "999.0.0-"+filepath.Base(filepath.Dir(old))[len("2.0.5-"):], sap.Name+".exe")
				if err := write(path, binary); err != nil {
					t.Fatal(err)
				}
				raw, _ := json.Marshal(history{"workbuddy": {path}})
				if err := write(filepath.Join(env.Root, "state.json"), raw); err != nil {
					t.Fatal(err)
				}
			} else {
				arch, code = "386", "ARCH_MISMATCH"
				if runtime.GOARCH == arch {
					arch = "amd64"
				}
			}
			before := footprint(t, filepath.Dir(env.Root))
			job := &upgrade{binary: binary, initial: true, arch: arch, probe: func(context.Context, string, bool) (string, error) {
				t.Fatal("started invalid recovery")
				return "", nil
			}}
			_, err := env.run("install", []string{"workbuddy"}, "", nil, job)
			requireInstallCode(t, err, code)
			if !reflect.DeepEqual(before, footprint(t, filepath.Dir(env.Root))) {
				t.Fatal("rejected recovery changed files")
			}
		})
	}
}

func TestPreflightRegisteredAndInvalidHistory(t *testing.T) {
	env, old, binary := recordedWorkBuddy(t)
	data, err := edit("workbuddy", nil, "", old)
	if err != nil {
		t.Fatal(err)
	}
	if err := write(env.Files["workbuddy"], data); err != nil {
		t.Fatal(err)
	}
	state, err := env.Preflight("workbuddy")
	if err != nil || state.Status != "installed" || state.Repairable {
		t.Fatal(state, err)
	}
	before := footprint(t, filepath.Dir(env.Root))
	job := &upgrade{binary: binary, initial: true, arch: runtime.GOARCH}
	_, err = env.run("install", []string{"workbuddy"}, "", nil, job)
	requireInstallCode(t, err, "ALREADY_INSTALLED")
	if !reflect.DeepEqual(before, footprint(t, filepath.Dir(env.Root))) {
		t.Fatal("duplicate changed files")
	}
	if err := write(filepath.Join(env.Root, "state.json"), []byte(`{"workbuddy":[]}`)); err != nil {
		t.Fatal(err)
	}
	_, err = env.Preflight("workbuddy")
	requireInstallCode(t, err, "HISTORY_INVALID")
}
