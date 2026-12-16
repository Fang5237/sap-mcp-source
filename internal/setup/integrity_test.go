package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVerificationScope(t *testing.T) {
	env := sandbox(t)
	src := filepath.Join(t.TempDir(), "test.exe")
	data := bytes.Repeat([]byte("12345"), 500001)
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := env.Apply("install", Clients, src)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	ctx := WithVerificationLog(context.Background(), func(n int64, _ time.Duration, ok bool) {
		calls++
		if calls == 1 && (!ok || int(n) != len(data)) {
			t.Errorf("hash %d %v", n, ok)
		}
	})
	snap, err := env.inspectContext(ctx)
	if err != nil || calls != 1 || snap.conflict() != nil {
		t.Fatal(err, calls, snap.issues)
	}
	p := current(snap.states[Clients[0]])
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if verifyFile(stop, p) {
		t.Fatal("accepted cancelled read")
	}
	if _, err = env.inspectContext(stop); err != context.Canceled {
		t.Fatal(err)
	}
	path, _ := windows.UTF16PtrFromString(p)
	h, e := windows.CreateFile(path, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	ok := intact(p)
	windows.CloseHandle(h)
	if ok {
		t.Fatal("accepted locked file")
	}
	for _, bad := range [][]byte{nil, []byte("tampered")} {
		if err = os.WriteFile(p, bad, 0600); err != nil {
			t.Fatal(err)
		}
		if env.CheckActionContext(ctx, "install", Clients) == nil {
			t.Fatal("reused stale hash")
		}
	}
	if calls != 4 {
		t.Fatal(calls)
	}
}

func TestVerificationReplacementAndTimeout(t *testing.T) {
	data := bytes.Repeat([]byte("a"), 16<<20)
	digest := sha256.Sum256(data)
	dir := filepath.Join(t.TempDir(), fmt.Sprintf("version-%x", digest[:8]))
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "binary.exe")
	other := p + ".new"
	stamp := time.Unix(1700000000, 0)
	for _, path := range []string{p, other} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if !intact(p) {
		t.Fatal("large file rejected")
	}
	// Simulate a path resolving to a different file after the last read,
	// even on Windows volumes that prevent replacing an open file.
	checked := false
	if verifyWithStat(context.Background(), p, func(string) (os.FileInfo, error) { checked = true; return os.Stat(other) }) || !checked {
		t.Fatal("identity mismatch missed")
	}
	expired, cancel := context.WithTimeout(context.Background(), -1)
	defer cancel()
	if verifyFile(expired, p) || expired.Err() != context.DeadlineExceeded {
		t.Fatal("deadline ignored")
	}
	// A synchronous OS call may return successfully after cancellation.
	// Its result must never authorize maintenance.
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if verifyWithStat(ctx, p, func(path string) (os.FileInfo, error) {
		stop()
		return os.Stat(path)
	}) || ctx.Err() != context.Canceled {
		t.Fatal("accepted late stat result")
	}
}

func TestPermissionAndRollbackScope(t *testing.T) {
	env := sandbox(t)
	src := filepath.Join(t.TempDir(), "mcp.exe")
	var old string
	for _, content := range []string{"first", "second"} {
		if err := os.WriteFile(src, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		path, err := env.Apply("install", Clients, src)
		if err != nil {
			t.Fatal(err)
		}
		if old == "" {
			old = path
		}
	}
	calls := 0
	ctx := WithVerificationLog(context.Background(), func(_ int64, _ time.Duration, _ bool) { calls++ })
	read := env.PermissionReader(ctx)
	for _, name := range Clients {
		if _, err := read(name); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	if err := env.CheckActionContext(ctx, "rollback", Clients); err != nil || calls != 3 {
		t.Fatal(err, calls)
	}
	if err := os.WriteFile(old, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Apply("rollback", Clients, ""); err == nil {
		t.Fatal("old version changed after preflight")
	}
}
