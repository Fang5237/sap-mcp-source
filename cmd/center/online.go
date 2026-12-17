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
	stage := "preflight"
	run := func() error {
		if f.Parse(args[1:]) != nil || f.NArg() != 0 || !update.ValidClient(*name) {
			return errors.New("请指定 --client workbuddy|codex|claude|claude-desktop")
		}
		out["client"] = *name
		env, e := setup.ForClient(*name)
		if e != nil {
			return e
		}
		state, e := env.Preflight(*name)
		if args[0] != "install" {
			if e != nil {
				return e
			}
			if state.Repairable && args[0] != "install-new" && args[0] != "status" {
				return setup.ErrRegistrationMissing
			}
		}
		v, a := state.Version, state.Arch
		out["installed_version"] = v
		switch args[0] {
		case "install", "install-new", "apply-update":
			if args[0] == "install-new" && state.Status == "installed" {
				return &setup.InstallationError{Code: "ALREADY_INSTALLED", Message: "已有安装记录，请使用管理中心检查更新"}
			}
			if args[0] == "apply-update" && *confirmed != sap.Version {
				return errors.New("升级需要用户确认")
			}
			if args[0] == "install" && update.Newer(sap.Version, v) {
				return errors.New("请通过检查更新确认升级")
			}
			if update.Newer(v, sap.Version) {
				return &setup.InstallationError{Code: "DOWNGRADE_BLOCKED", Message: "请使用新版管理中心，降级请使用回退"}
			}
			if *arch == "auto" {
				*arch = a
				if *arch == "" {
					*arch = setup.DetectArch()
				}
			}
			if *arch != "386" && *arch != "amd64" {
				return &setup.InstallationError{Code: "ARCH_REQUIRED", Message: "无法确定 SAP GUI 位数，请指定 --arch 386 或 amd64"}
			}
			if args[0] == "install-new" && state.Repairable && a != *arch {
				return &setup.InstallationError{Code: "ARCH_MISMATCH", Message: "所选位数与旧程序不一致，请在管理中心核对 SAP GUI 位数。"}
			}
			stage = "install"
			binary, e := serviceBytes(*arch)
			if e != nil {
				return e
			}
			out["arch"] = *arch
			if args[0] != "install" {
				if args[0] == "apply-update" && a != *arch {
					return errors.New("更新位数与现有程序不匹配")
				}
				out["repaired"], e = env.Online(*name, *arch, binary, args[0] == "install-new")
			} else {
				out["notes"], e = env.Maintain("install", []string{*name}, binary)
			}
			if e != nil {
				return e
			}
		case "rollback":
			stage = "rollback"
			if e = env.RollbackOnline(*name); e != nil {
				return e
			}
		case "check-update", "update":
			stage = "check_manifest"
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
			out["status"] = state.Status
			out["repairable"] = state.Repairable
			if state.Repairable {
				out["message"] = setup.ErrRegistrationMissing.Error()
			}
			out["arch"] = a
			out["last_update"] = update.Status(*name)
			return nil
		default:
			return errors.New("未知命令")
		}
		stage = "verify_installation"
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
		out["stage"], out["error_code"], out["retryable"] = stage, "INSTALL_FAILED", false
		var local *setup.InstallationError
		if errors.As(err, &local) {
			out["error_code"] = local.Code
			out["retryable"] = local.Code == "INSTALL_BUSY"
		}
		for k, v := range update.ErrorDetails(err) {
			out[k] = v
		}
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
