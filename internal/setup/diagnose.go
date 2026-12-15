package setup

import (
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

func (env Environment) Summary() string {
	h, _, e := env.load()
	if e != nil {
		return "安装记录异常，请勿覆盖配置"
	}
	found := env.Detected()
	var lines []string
	for _, n := range Clients {
		state := "未检测到"
		if slices.Contains(found, n) {
			state = "已检测，尚未配置"
		}
		if p := current(h[n]); p != "" {
			state = "配置或程序异常，请修复"
			if ok, _ := env.configured(n, p); ok {
				state = "配置正常，连接以客户端显示为准"
				if n == "workbuddy" {
					state = "配置正常，首次使用请检查信任"
				}
			}
		}
		lines = append(lines, n+"    "+state)
	}
	return strings.Join(lines, "\r\n")
}
func (env Environment) Program(name string) string {
	h, _, _ := env.load()
	p := current(h[name])
	if intact(p) {
		return p
	}
	return ""
}
func Probe(ctx context.Context, path string, live bool) (string, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, path, "serve")
	child.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	child.Dir = os.TempDir()
	cli := mcp.NewClient(&mcp.Implementation{Name: "SAP-local-test", Version: sap.Version}, nil)
	s, e := cli.Connect(ctx, &mcp.CommandTransport{Command: child}, nil)
	if e != nil {
		return "", fmt.Errorf("启动失败，请核对位数及程序文件")
	}
	defer s.Close()
	list, e := s.ListTools(ctx, nil)
	if e != nil {
		return "", fmt.Errorf("无法获取工具清单")
	}
	names := map[string]bool{}
	for _, v := range list.Tools {
		names[v.Name] = true
	}
	for _, v := range sap.VisibleTools() {
		if !names[v.Name] {
			return "", fmt.Errorf("工具缺失，请升级程序")
		}
	}
	if len(list.Tools) != len(sap.VisibleTools()) {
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

func SetReadOnly(on bool) error {
	p := filepath.Join(sap.Home(), "readonly")
	if !filepath.IsAbs(p) {
		return os.ErrInvalid
	}
	if on {
		return write(p, []byte("1"))
	}
	e := os.Remove(p)
	if os.IsNotExist(e) {
		return nil
	}
	return e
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
