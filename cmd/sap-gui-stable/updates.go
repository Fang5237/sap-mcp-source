package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"

	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/update"
)

func busy(active *atomic.Int32) bool {
	if active.Load() != 0 {
		return true
	}
	for _, job := range sap.RecentExports() {
		if job.State == "running" {
			return true
		}
	}
	return active.Load() != 0
}

func nextCheck(err error) time.Duration {
	if errors.Is(err, update.ErrBusy) {
		return 30 * time.Second
	}
	if err != nil {
		return time.Hour
	}
	return update.NoticeInterval
}

// This loop owns the dialog. Neither stdio nor the COM worker waits on it.
func automatic(ctx context.Context, name string, pending *atomic.Pointer[update.Manifest], active *atomic.Int32) {
	if !update.ValidClient(name) {
		return
	}
	delay := 8 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		m, err := update.Check(ctx, false)
		delay = nextCheck(err)
		pending.Store(nil)
		if err != nil || !update.Newer(m.Version, sap.Version) {
			continue
		}
		if busy(active) {
			delay = 30 * time.Second
			continue
		}
		delay = showUpdate(ctx, name, m, pending, prompt)
	}
}

func showUpdate(ctx context.Context, name string, m update.Manifest, pending *atomic.Pointer[update.Manifest], ask func(string, update.Manifest) (bool, bool)) time.Duration {
	unlock, err := update.LockPrompt(name)
	if err != nil {
		return nextCheck(err)
	}
	defer unlock()
	if ctx.Err() != nil {
		return update.NoticeInterval
	}
	delay, err := update.NoticeDelay(name, m.Version)
	if err != nil {
		return nextCheck(err)
	}
	if delay > 0 {
		return delay
	}
	yes, shown := ask(name, m)
	// Keep daily throttling for the advisory fallback and failed installs.
	if !shown {
		pending.Store(&m)
	}
	if shown && yes && ctx.Err() != nil {
		return update.NoticeInterval
	}
	_ = update.Snooze(name, m.Version)
	if !shown || !yes || ctx.Err() != nil {
		return update.NoticeInterval
	}
	if err := update.Install(ctx, name, runtime.GOARCH, sap.Version, m); err != nil {
		notify(name + " 更新未完成，请查看 SAP MCP 更新状态并核对当前版本。")
		return update.NoticeInterval
	}
	notify(name + " 已升级至 " + m.Version + "。请等待当前任务结束，保存工作并重启该客户端。")
	return update.NoticeInterval
}

func advisory(name string, pending *atomic.Pointer[update.Manifest], r sap.Result) {
	if r["ok"] != true || r["partial"] == true || r["state"] == "running" {
		return
	}
	if m := pending.Swap(nil); m != nil && update.Status(name).Stage != "restart_required" {
		r["update_notice"] = fmt.Sprintf("SAP MCP %s 可用。当前任务结束后，可要求检查或升级。", m.Version)
	}
}
func maintenance(ctx context.Context, name, tool string, args json.RawMessage) sap.Result {
	switch tool {
	case "sap_check_update", "sap_install_update", "sap_update_status":
	default:
		return nil
	}
	fail := func(msg string) sap.Result { return sap.Result{"ok": false, "error": msg} }
	var params map[string]any
	if len(args) > 0 && (json.Unmarshal(args, &params) != nil || len(params) != 0) {
		return fail("此工具不接受参数")
	}
	if !update.ValidClient(name) {
		return fail("请先使用新版管理中心为当前客户端执行安装或修复")
	}
	r := sap.Result{"ok": true, "client": name, "running_version": sap.Version}
	if tool == "sap_update_status" {
		s := update.Status(name)
		if s.Stage == "restart_required" && s.Version == sap.Version {
			s.Stage = "active"
		}
		r["update"] = s
		return r
	}
	m, e := update.Check(ctx, true)
	if e != nil {
		return fail(e.Error())
	}
	newer := update.Newer(m.Version, sap.Version)
	r["available"] = newer
	r["latest_version"] = m.Version
	r["notes"] = m.Notes
	if newer && tool == "sap_install_update" {
		unlock, err := update.LockPrompt(name)
		if err != nil {
			return fail("当前客户端已有更新提示，请先处理该窗口")
		}
		defer unlock()
		if state := update.Status(name); state.Stage == "restart_required" && !update.Newer(m.Version, state.Version) {
			r["restart_required"] = true
			r["message"] = "请等待当前任务结束，保存工作并重启对应客户端"
			return r
		}
		yes, shown := prompt(name, m)
		if !shown {
			return fail("无法显示更新确认窗口，未安装更新")
		}
		if !yes {
			if update.Snooze(name, m.Version) != nil {
				r["message"] = "已取消，未能保存提醒时间"
			}
			r["status"] = "cancelled"
			return r
		}
		if ctx.Err() != nil {
			return fail("更新请求已取消")
		}
		if e = update.Install(ctx, name, runtime.GOARCH, sap.Version, m); e != nil {
			return fail(e.Error())
		}
		r["restart_required"] = true
		r["message"] = "请先等待当前任务结束再重启客户端"
	}
	return r
}
