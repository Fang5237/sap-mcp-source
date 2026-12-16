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

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"sap-gui-stable/internal/host"
	"sap-gui-stable/internal/sap"
)

func server(h *host.Host) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: sap.Name, Version: sap.Version}, &mcp.ServerOptions{
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Instructions: "先检查健康状态，再列出连接，优先绑定已有空闲会话。辅助查询模式下，结构查询优先用 sap_run_query_template，检查个人设置页面结构并返回主菜单用 su3_structure。模板中断后请人工核对，不要改用通用事务或按键重试。保存、提交、过账或切换有未保存数据的窗口，每次都必须由用户明确授权。不要在消息中索取密码。操作超时请核实 SAP 实际状态，不要自动重试。读取长表请分页。查询先看 sap_get_selection_screen，批量填写后查看 matched、empty。matched=false 或 partial=true 时停止操作，提示本人核对，不执行报表。需要核对时优先 sap_check_query_fields，不要循环读原值。仅经用户明确要求用 sap_read_fields 选定多项原值。拒绝或超时立即停止。导出仅发起一次，running 用原 job_id 调用 sap_get_export_status，terminal=true 时停止所有后续操作，completed 时向用户报告文件名和行数。",
	})
	for _, spec := range sap.VisibleTools() {
		s.AddTool(&mcp.Tool{Name: spec.Name, Description: spec.Description, InputSchema: spec.Schema,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: spec.ReadOnly, DestructiveHint: &spec.Destructive}},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				if !sap.Allowed(spec.Name, sap.ReadOnly()) {
					return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "当前为只读模式"}}}, nil
				}
				r := h.Run(ctx, sap.Request{Name: spec.Name, Args: req.Params.Arguments})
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
	return server(h).Run(ctx, &mcp.StdioTransport{})
}
