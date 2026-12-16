package main

import (
	"context"
	"github.com/lxn/walk"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLogRetentionAndFrames(t *testing.T) {
	d := t.TempDir()
	now := time.Now()
	appendEvent(d, now.AddDate(0, 0, -15), "old")
	appendEvent(d, now, "heartbeat")
	appendEvent(d, now, "hang threshold=5")
	cleanLogs(d, now)
	files, _ := os.ReadDir(d)
	if len(files) != 2 {
		t.Fatal(files)
	}
	for _, f := range files {
		p := filepath.Join(d, f.Name())
		if err := os.Truncate(p, 4<<20); err != nil {
			t.Fatal(err)
		}
		appendEvent(d, now, "event")
		appendEvent(d, now, "hang event")
		st, _ := os.Stat(p)
		if st.Size() != 4<<20 {
			t.Fatal(st.Size())
		}
	}
	s := safeFrames("goroutine 1 [running]:\nmain.run(secret)\n\tC:/private/file.go:123\n")
	if !strings.Contains(s, "main.run") || strings.Contains(s, "secret") || strings.Contains(s, "private") {
		t.Fatal(s)
	}
}
func TestModalConfirmationRejectsQueuedActions(t *testing.T) {
	c := new(controller)
	for _, answer := range []bool{false, true} {
		got := c.confirm(func() bool {
			if c.confirm(func() bool { t.Fatal("nested confirmation"); return true }) {
				t.Fatal("unexpected approval")
			}
			c.start("queued", 1, false, func(context.Context) func() { return nil })
			prevent := false
			c.close(&prevent, 0)
			if !prevent || c.closing || c.generation != 0 {
				t.Fatal("modal owner changed")
			}
			return answer
		})
		if got != answer || c.confirming {
			t.Fatal("confirmation state leaked")
		}
	}
}

func TestTaskExclusionAndClose(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := controller{cancel: cancel, writing: true}
	prevent := false
	c.start("duplicate", 1, false, func(context.Context) func() { t.Fatal("duplicate"); return nil })
	c.close(&prevent, walk.CloseReason(0))
	if !prevent || ctx.Err() != nil || c.closing {
		t.Fatal("interrupted write")
	}
	c.writing = false
	prevent = false
	c.close(&prevent, 0)
	if prevent || !c.closing || ctx.Err() == nil || c.generation != 1 {
		t.Fatal("close did not cancel read")
	}
}
