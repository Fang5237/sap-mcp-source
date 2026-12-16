package main

import (
	"context"
	"fmt"
	"github.com/lxn/walk"
	"os"
	"path/filepath"
	"runtime"
	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/setup"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// All task state except the event channel belongs to the UI thread.
type controller struct {
	window           *walk.MainWindow
	dispatch         sync.Mutex
	status           *walk.TextEdit
	busy             func(bool)
	cancel           context.CancelFunc
	writing, closing bool
	confirming       bool
	generation       uint64
	events           chan string
}

// Serialize posting with WM_CLOSE so no worker touches a disposed Walk handle.
func (c *controller) queue(fn func()) {
	c.dispatch.Lock()
	defer c.dispatch.Unlock()
	if !c.closing {
		c.window.Synchronize(func() {
			if !c.closing {
				fn()
			}
		})
	}
}
func (c *controller) record(format string, args ...any) {
	select {
	case c.events <- fmt.Sprintf(format, args...):
	default:
	}
}

// A native message box pumps queued clicks while its caller is suspended.
// Keep the UI-thread gate held until the user's decision has returned.
func (c *controller) confirm(show func() bool) bool {
	if c.confirming || c.closing || c.cancel != nil {
		return false
	}
	c.confirming = true
	defer func() { c.confirming = false }()
	return show()
}

func (c *controller) start(stage string, seconds int, write bool, work func(context.Context) func()) {
	if c.confirming || c.closing || c.cancel != nil {
		return
	}
	c.generation++
	id := c.generation
	ctx, end := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	c.cancel = end
	c.writing = write
	previous := c.status.Text()
	c.busy(true)
	c.status.SetText(stage + "…")
	start := time.Now()
	c.record("start %s", stage)
	post := func(fn func()) {
		c.queue(func() {
			if !c.closing && id == c.generation && c.cancel != nil {
				fn()
			}
		})
	}
	timer := time.AfterFunc(3*time.Second, func() {
		post(func() {
			if ctx.Err() == nil {
				c.status.SetText(stage + "，已等待 3 秒，请稍候…")
			}
		})
	})
	done := make(chan struct{})
	go func() {
		select {
		case <-done:
			return
		case <-ctx.Done():
			post(func() {
				if write {
					c.status.SetText(stage + "耗时较长，正在等待写入完成，请勿重复操作。")
				} else if ctx.Err() == context.DeadlineExceeded {
					c.status.SetText(stage + "超时，请检查文件访问权限或连接，正在等待检查退出。")
				} else {
					c.status.SetText("正在取消检查…")
				}
			})
		}
	}()
	go func() {
		callback := work(setup.WithVerificationLog(ctx, func(n int64, d time.Duration, ok bool) {
			if !ok && ctx.Err() == context.Canceled {
				c.record("hash canceled bytes=%d duration=%s", n, d)
				return
			}
			c.record("hash bytes=%d duration=%s ok=%t", n, d, ok)
		}))
		timer.Stop()
		close(done)
		err := ctx.Err()
		c.record("finish %s duration=%s context=%v", stage, time.Since(start), err)
		post(func() {
			if err == nil && ctx.Err() == context.Canceled {
				err = context.Canceled
			}
			end()
			c.cancel = nil
			c.writing = false
			c.busy(false)
			if err != nil && !write {
				msg := "检测已取消。"
				if err == context.DeadlineExceeded {
					msg = stage + "超时，请检查文件访问权限或连接后重试。"
				}
				c.status.SetText(msg)
				return
			}
			c.status.SetText(previous)
			callback()
		})
	}()
}
func (c *controller) close(prevent *bool, _ walk.CloseReason) {
	if c.writing || c.confirming {
		*prevent = true
		return
	}
	c.dispatch.Lock()
	c.closing = true
	c.dispatch.Unlock()
	c.generation++
	if c.cancel != nil {
		c.cancel()
	}
}

func (c *controller) monitor(root string) func() {
	dir := filepath.Join(root, "logs")
	c.events = make(chan string, 128)
	quit := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		os.MkdirAll(dir, 0700)
		cleanLogs(dir, time.Now())
		for {
			select {
			case line := <-c.events:
				appendEvent(dir, time.Now(), line)
			case <-quit:
				for len(c.events) > 0 {
					appendEvent(dir, time.Now(), <-c.events)
				}
				appendEvent(dir, time.Now(), "exit")
				return
			}
		}
	}()
	c.record("start version=%s arch=%s go=%s pid=%d", sap.Version, runtime.GOARCH, runtime.Version(), os.Getpid())
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		var pending atomic.Bool
		var sent time.Time
		level := 0
		count := 0
		for {
			select {
			case <-quit:
				return
			case <-ticker.C:
				now := time.Now()
				count++
				if pending.CompareAndSwap(false, true) {
					if level > 0 {
						c.record("hang recovered after=%s", now.Sub(sent))
					}
					level = 0
					sent = now
					c.queue(func() { pending.Store(false) })
					if count%30 == 0 {
						c.record("heartbeat")
					}
					continue
				}
				elapsed := now.Sub(sent)
				for _, threshold := range []int{3, 5, 15} {
					if elapsed >= time.Duration(threshold)*time.Second && level < threshold {
						level = threshold
						c.record("hang threshold=%d duration=%s goroutines=%d", threshold, elapsed, runtime.NumGoroutine())
						if threshold == 5 {
							buf := make([]byte, 128<<10)
							n := runtime.Stack(buf, true)
							c.record("hang stack %s", safeFrames(string(buf[:n])))
						}
					}
				}
			}
		}
	}()
	return func() {
		close(quit)
		select {
		case <-finished:
		case <-time.After(time.Second):
		}
	}
}
func safeFrames(stack string) string {
	var b strings.Builder
	for _, l := range strings.Split(stack, "\n") {
		if strings.HasPrefix(l, "goroutine ") {
			b.WriteString(" | ")
			continue
		}
		if name, _, ok := strings.Cut(l, "("); ok && !strings.HasPrefix(name, "\t") {
			b.WriteString(name)
			b.WriteByte(' ')
		}
	}
	return b.String()
}
func cleanLogs(dir string, now time.Time) {
	items, _ := os.ReadDir(dir)
	for _, f := range items {
		if f.IsDir() {
			continue
		}
		for _, prefix := range []string{"center-", "center-hang-"} {
			d, e := time.ParseInLocation("2006-01-02.log", strings.TrimPrefix(f.Name(), prefix), now.Location())
			if strings.HasPrefix(f.Name(), prefix) && e == nil && d.Before(now.AddDate(0, 0, -14)) {
				os.Remove(filepath.Join(dir, f.Name()))
			}
		}
	}
}
func appendEvent(dir string, now time.Time, line string) {
	prefix := "center-"
	if strings.HasPrefix(line, "hang ") {
		prefix += "hang-"
	}
	path := filepath.Join(dir, prefix+now.Format("2006-01-02")+".log")
	f, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return
	}
	defer f.Close()
	msg := now.Format(time.RFC3339Nano) + " " + line + "\n"
	if st, e := f.Stat(); e == nil && st.Size()+int64(len(msg)) <= 4<<20 {
		f.WriteString(msg)
	}
}
