package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/setup"
	"sap-gui-stable/internal/update"
)

func command(args []string) int {
	f := flag.NewFlagSet("center", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	name := f.String("client", "", "")
	arch := f.String("arch", "auto", "")
	f.Bool("json", false, "")
	confirmed := f.String("confirm", "", "confirmed version")
	out := sap.Result{"ok": false, "status": "failed", "restart_required": false, "target_version": sap.Version}
	run := func() error {
		if f.Parse(args[1:]) != nil || f.NArg() != 0 || !update.ValidClient(*name) {
			return errors.New("请指定 --client workbuddy|codex|claude|claude-desktop")
		}
		out["client"] = *name
		env, e := setup.ForClient(*name)
		if e != nil {
			return e
		}
		v, a, e := env.Installed(*name)
		if e != nil && args[0] != "install" {
			return e
		}
		out["installed_version"] = v
		switch args[0] {
		case "install", "install-new", "apply-update":
			if args[0] == "install-new" && (e != nil || v != "") {
				return errors.New("已有安装记录，请使用管理中心检查更新")
			}
			if args[0] == "apply-update" && *confirmed != sap.Version {
				return errors.New("升级需要用户确认")
			}
			if args[0] == "install" && update.Newer(sap.Version, v) {
				return errors.New("请通过检查更新确认升级")
			}
			if update.Newer(v, sap.Version) {
				return errors.New("请使用新版管理中心，降级请使用回退")
			}
			if *arch == "auto" {
				*arch = a
				if *arch == "" {
					*arch = setup.DetectArch()
				}
			}
			if *arch != "386" && *arch != "amd64" {
				return errors.New("无法确定 SAP GUI 位数，请指定 --arch 386 或 amd64")
			}
			binary, e := serviceBytes(*arch)
			if e != nil {
				return e
			}
			out["arch"] = *arch
			if args[0] != "install" {
				if args[0] == "apply-update" && a != *arch {
					return errors.New("更新位数与现有程序不匹配")
				}
				e = env.Online(*name, *arch, binary, args[0] == "install-new")
			} else {
				out["notes"], e = env.Maintain("install", []string{*name}, binary)
			}
			if e != nil {
				return e
			}
		case "rollback":
			if e = env.RollbackOnline(*name); e != nil {
				return e
			}
		case "check-update", "update":
			if v == "" {
				return errors.New("当前客户端尚未安装")
			}
			m, e := update.Check(context.Background(), true)
			if e != nil {
				return e
			}
			out["target_version"] = m.Version
			out["notes"] = m.Notes
			out["available"] = update.Newer(m.Version, v)
			out["status"] = "checked"
			if args[0] == "check-update" || !update.Newer(m.Version, v) {
				return nil
			}
			if *confirmed != m.Version {
				return errors.New("请先确认升级版本，再传入 --confirm 及对应版本号")
			}
			if e = update.Install(context.Background(), *name, a, v, m); e != nil {
				return e
			}
		case "status":
			out["status"] = "not_installed"
			if v != "" {
				out["status"] = "installed"
			}
			out["arch"] = a
			out["last_update"] = update.Status(*name)
			return nil
		default:
			return errors.New("未知命令")
		}
		v, a, e = env.Installed(*name)
		if e != nil {
			return e
		}
		out["installed_version"] = v
		out["target_version"] = v
		out["arch"] = a
		out["restart_required"] = true
		out["status"] = "restart_required"
		return nil
	}
	code := 0
	if err := run(); err != nil {
		out["error"] = setup.MaintenanceMessage(err)
		out["status"] = "failed"
		code = 1
	} else {
		out["ok"] = true
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	return code
}
