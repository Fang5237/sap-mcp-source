package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"slices"
	"strings"
	"syscall"
	"time"
)

func (env Environment) Summary() string                           { return env.SummaryContext(context.Background()) }
func (env Environment) SummaryContext(ctx context.Context) string { return env.summary(ctx, false) }
func (env Environment) CenterSummary(ctx context.Context) string  { return env.summary(ctx, true) }
func (env Environment) summary(ctx context.Context, center bool) string {
	snap, e := env.inspectContext(ctx)
	if e != nil {
		return e.Error()
	}
	found := env.Detected()
	var lines []string
	for _, n := range env.clients() {
		state := "未检测到"
		if slices.Contains(found, n) {
			state = "已检测，尚未配置"
		}
		if issue := snap.issues[n]; issue != nil {
			if center {
				b, err := read(env.Files[n])
				if err != nil {
					lines = append(lines, n+" 配置不可读，请核对访问权限。")
					continue
				}
				if n == "workbuddy" && current(snap.states[n]) != "" {
					if state, err := env.installation(ctx, n, snap.states, b); err == nil && state.Repairable {
						lines = append(lines, ErrRegistrationMissing.Message)
						continue
					}
				}
				if _, _, err = decodeServers(n, bytes.TrimPrefix(b, []byte{239, 187, 191})); err != nil {
					lines = append(lines, n+" 配置格式异常或存在重复项，已保留。请联系 IT。")
					continue
				}
				lines = append(lines, n+" 配置与安装记录不一致或程序异常。退出客户端后可安装 / 修复。")
				continue
			}
			if n == "workbuddy" && snap.removedWorkBuddy() {
				lines = append(lines, restoreWorkBuddy)
				continue
			}
			if issue != missingProgram {
				lines = append(lines, issue.Error())
				continue
			}
			state = "配置或程序异常，程序缺失"
		} else if current(snap.states[n]) != "" {
			state = "配置正常，连接以客户端显示为准"
			if n == "workbuddy" {
				state = "配置正常，首次使用可能需信任"
			}
		}
		lines = append(lines, n+"    "+state)
	}
	return strings.Join(lines, "\r\n")
}

// CheckClients is local UI output. It includes the executable path for the
// user's WorkBuddy trust decision and must never enter SupportPreview.
func (env Environment) CheckClients(ctx context.Context, names []string, live bool) string {
	return env.checkClients(ctx, names, live, Probe)
}

func (env Environment) checkClients(ctx context.Context, names []string, live bool, probe func(context.Context, string, bool) (string, error)) string {
	if ctx.Err() != nil {
		return "检测已取消。"
	}
	if len(names) == 0 {
		return "请先选择客户端。"
	}
	snap, err := env.inspectContext(ctx)
	if err != nil {
		return err.Error()
	}
	blocked := snap.conflict()
	var paths, lines []string
	groups := make(map[string][]string)
	for _, name := range names {
		if ctx.Err() != nil {
			return "检测已取消。"
		}
		label := map[string]string{"codex": "Codex", "workbuddy": "WorkBuddy", "claude": "Claude Code", DesktopClient: "Claude Desktop"}[name]
		path := current(snap.states[name])
		if issue := snap.issues[name]; issue != nil {
			if name == "workbuddy" && snap.removedWorkBuddy() {
				lines = append(lines, restoreWorkBuddy)
				continue
			}
			msg := "配置或程序异常。" + stopAdvice
			if issue == missingProgram && blocked == nil {
				msg = issue.Error()
			}
			lines = append(lines, label+" 未检查："+msg)
			continue
		}
		if path == "" {
			msg := "尚未安装，请先点「安装 / 修复」。"
			if blocked != nil {
				msg = blocked.Error()
			}
			lines = append(lines, label+" 未检查："+msg)
			continue
		}
		if len(groups[path]) == 0 {
			paths = append(paths, path)
		}
		groups[path] = append(groups[path], label)
	}
	for _, path := range paths {
		if ctx.Err() != nil {
			return "检测已取消。"
		}
		clients := groups[path]
		report, err := probe(ctx, path, live)
		if ctx.Err() != nil {
			return "检测已取消。"
		}
		if err != nil {
			report += " 检查未完成：" + err.Error()
		}
		lines = append(lines, strings.Join(clients, "、")+" 配置和程序完整。"+strings.TrimSpace(report))
		if err == nil && slices.Contains(clients, "WorkBuddy") {
			lines = append(lines, "WorkBuddy 如提示信任，请本人核对服务名 "+sap.Name+" 和下方程序路径。不一致请取消。", path)
		}
	}
	if len(paths) > 0 {
		lines = append(lines, "本机自检无法确认客户端已连接。请在客户端查看 "+sap.Name+" 的工具列表。")
	}
	return strings.Join(lines, "\r\n")
}
func Probe(ctx context.Context, path string, live bool) (string, error) {
	return probeService(ctx, path, live, false)
}
func verifyService(ctx context.Context, path string, live bool) (string, error) {
	return probeService(ctx, path, live, true)
}
func probeService(ctx context.Context, path string, live, strict bool) (string, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, path, "serve")
	child.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	child.Dir = os.TempDir()
	cli := mcp.NewClient(&mcp.Implementation{Name: "SAP-local-test", Version: sap.Version}, nil)
	initCtx, finish := context.WithTimeout(ctx, 15*time.Second)
	defer finish()
	s, e := cli.Connect(initCtx, &mcp.CommandTransport{Command: child}, nil)
	if e != nil {
		return "", fmt.Errorf("启动失败，请核对位数及程序文件")
	}
	defer s.Close()
	if strict {
		info := s.InitializeResult().ServerInfo
		if info == nil || info.Name != sap.Name || info.Version != sap.Version || len(sap.Tools()) != 48 {
			return "", fmt.Errorf("内置服务名称、版本或工具数量不匹配")
		}
	}
	list, e := s.ListTools(initCtx, nil)
	if e != nil {
		return "", fmt.Errorf("无法获取工具清单")
	}
	names := map[string]bool{}
	for _, v := range list.Tools {
		names[v.Name] = true
	}
	for _, v := range sap.Tools() {
		if !names[v.Name] {
			return "", fmt.Errorf("工具缺失，请升级程序")
		}
	}
	if len(list.Tools) != len(sap.Tools()) {
		return "", fmt.Errorf("工具数量不一致")
	}
	report := fmt.Sprintf("MCP 本机握手通过，%d 项工具，耗时 %d 毫秒。", len(names), time.Since(start).Milliseconds())
	if !live {
		return report, nil
	}
	v, e := s.CallTool(ctx, &mcp.CallToolParams{Name: "sap_health_check"})
	if e != nil || v.IsError {
		return report, fmt.Errorf("SAP 检测失败，请检查登录和脚本设置")
	}
	b, _ := json.Marshal(v.StructuredContent)
	var r struct {
		Checks []struct {
			Item, Detail string
			OK           bool
		}
	}
	if json.Unmarshal(b, &r) != nil || len(r.Checks) == 0 {
		return report, fmt.Errorf("检测响应不完整")
	}
	for _, x := range r.Checks {
		status := "通过"
		if !x.OK {
			status = "请检查"
		}
		report += "\r\n" + x.Item + "  ·  " + status + "  " + x.Detail
	}
	return report, nil
}
func SystemSummary() string {
	return systemSummary(true)
}
func systemSummary(probeWrite bool) string {
	v := windows.RtlGetVersion()
	desc := fmt.Sprintf("Windows %d.%d · %d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
	if v.BuildNumber >= 22000 {
		desc = fmt.Sprintf("Windows 11 · %d", v.BuildNumber)
	}
	if windows.GetCurrentProcessToken().IsElevated() {
		desc += "    管理员权限"
	} else {
		desc += "    普通用户权限"
	}
	dir := sap.ExportDir()
	if dir == "" {
		return desc + "\r\n无法访问导出目录，请重新选择。"
	}
	if !probeWrite {
		info, err := os.Stat(dir)
		if os.IsNotExist(err) {
			return desc + "\r\n导出目录尚未创建，未测试写入。"
		}
		if err != nil || !info.IsDir() {
			return desc + "\r\n无法访问导出目录，请重新选择。"
		}
		return desc + "\r\n导出目录存在，写入权限请用本机自检确认。"
	}
	if os.MkdirAll(dir, 0700) != nil || !sap.LocalDirectory(dir) {
		return desc + "\r\n无法访问导出目录，请重新选择。"
	}
	f, e := os.CreateTemp(dir, ".sap-check-*")
	if e != nil {
		return desc + "\r\n导出目录不可写"
	}
	closeErr := f.Close()
	if err := os.Remove(f.Name()); err != nil || closeErr != nil {
		return desc + "\r\n导出目录测试文件关闭或清理失败，请联系 IT。"
	}
	p, err := nativePath(dir)
	var free uint64
	if err == nil && windows.GetDiskFreeSpaceEx(p, &free, nil, nil) == nil {
		desc += fmt.Sprintf("\r\n导出目录可写，剩余 %.1f GB", float64(free)/(1<<30))
	} else {
		desc += "\r\n导出目录可写，无法获取剩余空间。"
	}
	return desc
}

func SetExportDir(p string) error {
	if !filepath.IsAbs(sap.Home()) || !sap.LocalDirectory(p) {
		return os.ErrInvalid
	}
	f, e := os.CreateTemp(p, ".check-*")
	if e != nil {
		return e
	}
	f.Close()
	if e = os.Remove(f.Name()); e != nil {
		return e
	}
	return write(filepath.Join(sap.Home(), "export-dir"), []byte(p))
}
