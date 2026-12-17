package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"sap-gui-stable/internal/update"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"sap-gui-stable/internal/host"
	"sap-gui-stable/internal/sap"
)

func server(ctx context.Context, h *host.Host, client string) *mcp.Server {
	var pending atomic.Pointer[update.Manifest]
	var active atomic.Int32
	go automatic(ctx, client, &pending, &active)
	s := mcp.NewServer(&mcp.Implementation{Name: sap.Name, Version: sap.Version}, &mcp.ServerOptions{
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Instructions: "工具授权只由当前智能体的原生权限策略处理。遵守拒绝、询问、完全允许设置，不额外索取口头确认。遇到拒绝、取消、超时或结果不确定时停止，不得改用其他工具重试。只在用户要求的业务范围内操作，不在对话中索取密码。先检查健康状态并列出连接，优先绑定已有空闲会话。绑定后优先 sap_inspect_context 一次查看结构和状态，避免重复检查，检查个人设置页面结构并返回主菜单用 su3_structure。模板中断后人工核对。标准筛选页须 selection_screen=true，优先 sap_set_batch_fields，查看 matched 和 empty，全部 matched=true 不再回读，确需复核用 sap_check_query_fields。matched=false、partial=true、FILTER_UNAVAILABLE 或 COM_ERROR 时停止并提示核对，遇到 filter_reason 时说明具体原因，不回读原值或执行报表。仅在确需原值时使用 sap_read_fields 一次读取选定字段。标准报表执行后直接使用返回的控件结构定位表格。读取长表请分页。导出只发起一次，running 用原 job_id 调用 sap_get_export_status，terminal=true 时停止后续操作，completed 时报告文件名和行数。",
	})
	for _, spec := range sap.Tools() {
		s.AddTool(&mcp.Tool{Name: spec.Name, Description: spec.Description, InputSchema: spec.Schema,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: spec.ReadOnly, DestructiveHint: &spec.Destructive}},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				active.Add(1)
				defer active.Add(-1)
				r := maintenance(ctx, client, spec.Name, req.Params.Arguments)
				if r == nil {
					r = h.Run(ctx, sap.Request{Name: spec.Name, Args: req.Params.Arguments})
					advisory(client, &pending, r)
				}
				// Include failures before worker dispatch and uncertain worker exits.
				if r["ok"] != true || r["partial"] == true {
					r["terminal"], r["next_action"] = true, "stop"
				}
				b, e := json.Marshal(r)
				if e != nil {
					return nil, fmt.Errorf("工具结果无法序列化")
				}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}, StructuredContent: r, IsError: r["error"] != nil}, nil
			})
	}
	return s
}
func main() {
	if run() != nil {
		fmt.Fprintln(os.Stderr, "SAP GUI Stable 启动或通信失败。")
		os.Exit(1)
	}
}
func run() error {
	mode := "serve"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	switch mode {
	case "version", "--version":
		fmt.Printf("%s %s windows/%s\n", sap.Name, sap.Version, runtime.GOARCH)
		return nil
	case "worker":
		return sap.Worker(os.Stdin, os.Stdout)
	case "help", "--help", "-h":
		fmt.Println("sap-gui-stable [serve|doctor|version]")
		return nil
	case "doctor", "serve":
	default:
		return fmt.Errorf("unknown command")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	h := host.New()
	defer h.Close()
	if mode == "doctor" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(h.Run(ctx, sap.Request{Name: "sap_health_check"}))
	}
	client := ""
	if len(os.Args) == 3 {
		client = os.Args[2]

	}
	return server(ctx, h, client).Run(ctx, &mcp.StdioTransport{})
}
