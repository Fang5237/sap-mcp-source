// Bootstrap is a stable, independently pinned first-install entry point.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"sap-gui-stable/internal/update"
	"strings"
)

func ask(s string, flags uint32) int32 {
	title, _ := windows.UTF16PtrFromString("SAP MCP · 首次安装")
	body, _ := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	v, _ := windows.MessageBox(0, body, title, flags)
	return v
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
	run := func() error {
		if !update.ValidClient(*name) || flag.NArg() != 0 {
			return fmt.Errorf("请选择单个客户端")
		}
		ctx := context.Background()
		m, e := update.Check(ctx, true)
		if e != nil {
			return e
		}
		return update.Apply(ctx, m, *name, *arch, true, func(string) {})
	}
	e := run()
	msg := "安装验证通过，请重启当前客户端"
	if e != nil {
		msg = e.Error()
	}
	if *machine {
		json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": e == nil, "client": *name, "message": msg, "restart_required": e == nil})
	} else {
		ask(msg, 0x40)
	}
	if e != nil {
		os.Exit(1)
	}
}
