// Bootstrap is a stable, independently pinned first-install entry point.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"maps"
	"os"
	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/setup"
	"sap-gui-stable/internal/update"
	"strings"

	"golang.org/x/sys/windows"
)

func ask(s string, flags uint32) int32 {
	title, _ := windows.UTF16PtrFromString("SAP MCP · 安装与恢复")
	body, _ := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	v, _ := windows.MessageBox(0, body, title, flags)
	return v
}
func install(ctx context.Context, name, arch string) map[string]any {
	out := map[string]any{"ok": false, "client": name, "status": "failed", "restart_required": false, "repaired": false}
	fail := func(err error) map[string]any {
		out["stage"], out["error_code"], out["retryable"] = "preflight", "LOCAL_IO_ERROR", false
		out["message"] = "无法读取或保存安装信息，请检查当前用户的目录权限和磁盘空间。"
		var local *setup.InstallationError
		detail := update.ErrorDetails(err)
		switch {
		case errors.As(err, &local):
			out["error_code"], out["message"], out["retryable"] = local.Code, local.Message, local.Code == "INSTALL_BUSY"
		case errors.Is(err, update.ErrBusy):
			out["error_code"], out["message"], out["retryable"] = "INSTALL_BUSY", err.Error(), true
		case detail != nil:
			maps.Copy(out, detail)
			out["message"] = err.Error()
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			out["error_code"], out["message"] = "CANCELLED", "操作超时或已取消，请核对当前安装状态。"
		}
		return out
	}
	if !update.ValidClient(name) || (arch != "auto" && arch != "386" && arch != "amd64") {
		return fail(&setup.InstallationError{Code: "INVALID_ARGUMENT", Message: "请选择单个客户端和有效的 SAP GUI 位数。"})
	}
	env, err := setup.ForClient(name)
	if err != nil {
		return fail(err)
	}
	local, err := env.PreflightContext(ctx, name)
	if err != nil {
		return fail(err)
	}
	if local.Status == "installed" {
		out["ok"], out["status"], out["stage"] = true, "already_installed", "preflight"
		out["installed_version"], out["arch"] = local.Version, local.Arch
		out["message"] = "已安装 SAP MCP " + local.Version + "，已跳过重复安装。如需升级，请检查更新。"
		return out
	}
	if local.Repairable {
		if arch != "auto" && arch != local.Arch {
			return fail(&setup.InstallationError{Code: "ARCH_MISMATCH", Message: "所选位数与旧程序不一致，请在管理中心核对 SAP GUI 位数。"})
		}
		arch = local.Arch
	}
	m, err := update.Check(ctx, true)
	if err != nil {
		return fail(err)
	}
	if update.Newer(sap.Version, m.Version) || update.Newer(local.Version, m.Version) {
		return fail(&update.Failure{Stage: "verify_manifest", Code: "DOWNGRADE_BLOCKED", Message: "在线清单早于引导程序或已安装版本，已停止安装，请稍后核对正式版本。"})
	}
	receipt, err := update.Apply(ctx, m, name, arch, true, func(string) {})
	if err != nil {
		return fail(err)
	}
	out["ok"], out["status"], out["restart_required"] = true, "restart_required", true
	out["stage"], out["installed_version"], out["arch"], out["repaired"] = "complete", receipt.Installed, receipt.Arch, receipt.Repaired
	out["message"] = "安装验证通过，请重启当前客户端。"
	if receipt.Repaired {
		out["message"] = "已恢复 WorkBuddy 中缺失的 SAP MCP 配置，安装验证通过，请重启 WorkBuddy。"
	}
	return out
}
func main() {
	name := flag.String("client", "", "workbuddy, codex, claude, claude-desktop")
	arch := flag.String("arch", "auto", "auto, 386, amd64")
	machine := flag.Bool("json", false, "JSON result")
	flag.Parse()
	if *name == "" && !*machine {
		for _, c := range []string{"workbuddy", "codex", "claude", "claude-desktop"} {
			v := ask("是否安装到 "+c+"？选择否切换到下一个客户端，取消则退出。", 3)
			if v == 2 {
				return
			}
			if v == 6 {
				*name = c
				break
			}
		}
	}
	if flag.NArg() != 0 {
		*name = ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), update.OperationTimeout)
	out := install(ctx, *name, *arch)
	cancel()
	if *machine {
		if json.NewEncoder(os.Stdout).Encode(out) != nil {
			os.Exit(2)
		}
	} else {
		ask(out["message"].(string), 0x40)
	}
	if out["ok"] != true {
		os.Exit(1)
	}
}
