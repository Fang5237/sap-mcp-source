package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sap-gui-stable/internal/setup"
	"slices"
	"strings"
)

func run() (result error) {
	env, e := setup.User()
	if e != nil {
		return e
	}
	arch := setup.DetectArch()
	action := "install"
	var clients []string
	if len(os.Args) == 1 {
		input := bufio.NewReader(os.Stdin)
		ask := func(question string) string {
			fmt.Print(question)
			line, _ := input.ReadString('\n')
			return strings.TrimSpace(line)
		}
		defer func() {
			if result != nil {
				fmt.Fprintln(os.Stderr, "操作失败", setup.MaintenanceMessage(result))
			}
			ask("\n按回车键退出。")
		}()
		fmt.Printf("SAP GUI Stable · 当前用户安装\nSAP GUI 位数 %s，客户端 %s\n", setup.ArchLabel(arch), strings.Join(env.Detected(), " / "))
		choice := ask("1 安装或升级   2 查看状态   3 回滚   4 卸载   0 退出\n请选择 [0] ")
		switch choice {
		case "1":
		case "2":
			action = "status"
		case "3":
			action = "rollback"
		case "4":
			action = "uninstall"
		case "", "0":
			return nil
		default:
			return fmt.Errorf("无效选择")
		}
		if arch == "" && action == "install" {
			arch = ask("请按实际使用的 SAP GUI 选择，不能仅凭 Windows 位数判断。32 位输入 386，64 位输入 amd64，不确定请回车退出并联系 IT ")
			if arch == "" {
				return nil
			}
		}
		selected := ask("输入客户端名，多个以英文逗号分隔，直接回车选择所有已检测客户端 ")
		if selected == "" {
			clients = env.Detected()
		} else {
			clients = strings.Split(selected, ",")
		}
	} else {
		action = os.Args[1]
		opts := flag.NewFlagSet("setup", flag.ContinueOnError)
		selection := opts.String("clients", "auto", "auto | all | codex,workbuddy,claude | claude-desktop")
		opts.StringVar(&arch, "arch", arch, "386 | amd64")
		if e = opts.Parse(os.Args[2:]); e != nil {
			return e
		}
		switch *selection {
		case "all":
			clients = setup.Clients
		case "auto":
			clients = env.Detected()
		default:
			clients = strings.Split(*selection, ",")
		}
	}
	allowed := setup.Clients
	if len(clients) == 1 && clients[0] == setup.DesktopClient {
		env, e = setup.Desktop()
		if e != nil {
			return e
		}
		allowed = []string{setup.DesktopClient}
	}
	for i, c := range clients {
		clients[i] = strings.TrimSpace(strings.ToLower(c))
		if !slices.Contains(allowed, clients[i]) || slices.Contains(clients[:i], clients[i]) {
			return fmt.Errorf("客户端名称重复或不正确")
		}
	}
	if action == "status" {
		return env.Status(clients)
	}
	if action == "install" && arch != "386" && arch != "amd64" {
		return fmt.Errorf("请指定 -arch 386 或 -arch amd64")
	}
	self, e := os.Executable()
	if e != nil {
		return e
	}
	source := filepath.Join(filepath.Dir(self), "bin", "windows-"+arch, "sap-gui-stable.exe")
	if _, e = env.Apply(action, clients, source); e != nil {
		return e
	}
	fmt.Println("完成", action, strings.Join(clients, ","))
	return env.Status(clients)
}
func main() {
	if e := run(); e != nil {
		if len(os.Args) > 1 {
			fmt.Fprintln(os.Stderr, "操作失败", setup.MaintenanceMessage(e))
		}
		os.Exit(1)
	}
}
