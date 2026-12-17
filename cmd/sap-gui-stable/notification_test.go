package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/update"
)

func TestNotificationScheduling(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var active atomic.Int32
	if busy(&active) || nextCheck(nil) != 24*time.Hour || nextCheck(errors.New("offline")) != time.Hour {
		t.Fatal("schedule")
	}
	active.Add(1)
	if !busy(&active) {
		t.Fatal("active request")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var pending atomic.Pointer[update.Manifest]
	automatic(ctx, "codex", &pending, &active)
	automatic(context.Background(), "unknown", &pending, &active)
}

func TestNotificationChoices(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LOCALAPPDATA", home)
	var pending atomic.Pointer[update.Manifest]
	m := update.Manifest{Version: "9.1.1"}
	calls := 0
	later := func(name string, v update.Manifest) (bool, bool) {
		calls++
		if name != "codex" || v != m {
			t.Fatal(name, v)
		}
		if release, err := update.LockPrompt(name); err == nil {
			release()
			t.Fatal("duplicate prompt")
		}
		release, err := update.LockPrompt("claude")
		if err != nil {
			t.Fatal(err)
		}
		release()
		return false, true
	}
	show := func() { showUpdate(context.Background(), "codex", m, &pending, later) }
	show()
	show()
	if calls != 1 || pending.Load() != nil || update.Status("codex").Stage != "idle" {
		t.Fatal(calls)
	}
	path := filepath.Join(home, "SAPGUIStable", "updates", "codex.notice")
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	show()
	m.Version = "9.1.2"
	show()
	if calls != 3 {
		t.Fatal(calls)
	}
	showUpdate(context.Background(), "workbuddy", m, &pending, func(string, update.Manifest) (bool, bool) { return false, false })
	r := sap.Result{"ok": true}
	advisory("workbuddy", &pending, r)
	if r["update_notice"] == nil || pending.Load() != nil {
		t.Fatal(r)
	}
}

func TestPromptAcrossProcesses(t *testing.T) {
	const mode = "SAP_TEST_NOTICE_CHILD"
	if phase := os.Getenv(mode); phase != "" {
		var pending atomic.Pointer[update.Manifest]
		called := false
		d := showUpdate(context.Background(), "codex", update.Manifest{Version: "9.1.1"}, &pending, func(string, update.Manifest) (bool, bool) { called = true; return false, true })
		switch phase {
		case "locked":
			if called || d != 30*time.Second {
				t.Fatal(called, d)
			}
		case "released":
			if !called || d != 24*time.Hour {
				t.Fatal(called, d)
			}
		case "dismissed":
			if called || d < 23*time.Hour || d > 24*time.Hour {
				t.Fatal(called, d)
			}
		default:
			t.Fatal("unexpected phase")
		}
		return
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	child := func(phase string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPromptAcrossProcesses$")
		cmd.Env = append(os.Environ(), mode+"="+phase)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", phase, err, out)
		}
	}
	func() {
		unlock, err := update.LockPrompt("codex")
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		child("locked")
	}()
	child("released")
	child("dismissed")
}

func TestNoticeAfterLongDialogAndPromptContention(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LOCALAPPDATA", home)
	var pending atomic.Pointer[update.Manifest]
	m := update.Manifest{Version: "9.1.1"}
	path := filepath.Join(home, "SAPGUIStable", "updates", "codex.notice")
	ctx := context.Background()
	never := func(string, update.Manifest) (bool, bool) { t.Fatal("unexpected prompt"); return false, false }
	retry := func() time.Duration { return showUpdate(ctx, "codex", m, &pending, never) }
	release, err := update.LockPrompt("codex")
	if err != nil {
		t.Fatal(err)
	}
	d := retry()
	release() // owner exited before a decision
	if d != 30*time.Second {
		t.Fatal(d)
	}
	later := func(string, update.Manifest) (bool, bool) {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("premature notice", err)
		}
		// Simulate a dialog left open beyond the daily interval.
		if err := os.WriteFile(path, []byte(m.Version), 0600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-25 * time.Hour)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		if d := retry(); d != 30*time.Second {
			t.Fatal(d)
		}
		return false, true
	}
	if d := showUpdate(ctx, "codex", m, &pending, later); d != 24*time.Hour {
		t.Fatal(d)
	}
	if d := retry(); d < 24*time.Hour-time.Minute || d > 24*time.Hour {
		t.Fatal(d)
	}
	old := time.Now().Add(-23 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if d := retry(); d < 59*time.Minute || d > 61*time.Minute {
		t.Fatal(d)
	}
}

func TestDeferWhileExportOwnsLease(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	id := "SAP-" + rand.Text()
	dir := filepath.Join(sap.Home(), "exports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(sap.ExportRecord{ID: id, State: "running", Rows: 384, Total: 1662, Updated: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, id+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	name, _ := windows.UTF16PtrFromString("Local\\SAPGUIStable.v1.export-" + id)
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		t.Fatal(err)
	}
	var active atomic.Int32
	held := busy(&active)
	if err = windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	if !held || busy(&active) {
		t.Fatal("running export must defer until the worker releases its lease")
	}
}
