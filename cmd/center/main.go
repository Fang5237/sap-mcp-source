package main

import (
	"context"
	"fmt"
	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"os"
	"os/exec"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/setup"
	"sap-gui-stable/internal/update"
	"slices"
	"strings"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] != "--check-bundle" && os.Args[1] != "--check-ui" {
		os.Exit(command(os.Args[1:]))
	}
	// Never propagate the isolated C/E runtime switch to child processes.
	if os.Getenv("SAP_CENTER_STRESS_PREEMPT") == "1" && os.Getenv("GODEBUG") == "asyncpreemptoff=1" {
		os.Unsetenv("SAP_CENTER_STRESS_PREEMPT")
		os.Unsetenv("GODEBUG")
	}
	if len(os.Args) == 2 && os.Args[1] == "--check-bundle" {
		for _, arch := range []string{"386", "amd64"} {
			if _, err := serviceBytes(arch); err != nil {
				os.Exit(4)
			}
		}
		dir, err := os.MkdirTemp("", "sap-check-")
		if err != nil {
			os.Exit(5)
		}
		_, err = manual(dir)
		os.RemoveAll(dir)
		if err != nil {
			os.Exit(6)
		}
		return
	}
	smoke := len(os.Args) == 2 && os.Args[1] == "--check-ui"
	var w *walk.MainWindow
	var viewport *walk.ScrollView
	var status *walk.TextEdit
	var boxes [3]*walk.CheckBox
	var arch *walk.ComboBox
	env, e := setup.User()
	if e != nil {
		walk.MsgBox(nil, "初始化失败", "无法定位个人配置目录", walk.MsgBoxIconError)
		return
	}
	desktop, deskErr := setup.Desktop()
	if !smoke {
		if e = env.Recover(); e != nil {
			walk.MsgBox(nil, "安装恢复失败", setup.MaintenanceMessage(e), walk.MsgBoxIconError)
			return
		}
		if deskErr == nil {
			deskErr = desktop.Recover()
		}
	}

	c := new(controller)
	arches := []string{"", "386", "amd64"}
	labels := []string{"请选择 SAP 位数", setup.ArchLabel(arches[1]), setup.ArchLabel(arches[2])}
	idx := 0
	initial := true
	refresh := func(note string) {
		first := initial
		c.start("正在读取安装状态", 10, false, func(ctx context.Context) func() {
			var found []string
			var index int
			if first {
				found = env.Detected()
				index = max(0, slices.Index(arches, setup.DetectArch()))
			}
			summary := env.CenterSummary(ctx)
			if deskErr == nil {
				summary += "\r\n" + desktop.CenterSummary(ctx)
			}
			dir := sap.ExportDir()
			return func() {
				if first {
					initial = false
					idx = index
					arch.SetCurrentIndex(idx)
					for i, b := range boxes {
						b.SetChecked(slices.Contains(found, setup.Clients[i]))
					}
				}
				status.SetText(note + "\r\n\r\n" + summary + "\r\n\r\n导出位置  " + dir)
			}
		})
	}
	confirm := func(msg string) bool {
		return c.confirm(func() bool {
			return walk.MsgBox(w, "请确认", msg, walk.MsgBoxYesNo|walk.MsgBoxDefButton2|walk.MsgBoxIconWarning) == walk.DlgCmdYes
		})
	}
	open := func(p string) {
		go func() {
			if !filepath.IsAbs(p) || exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"), p).Start() != nil {
				c.queue(func() { refresh("无法打开，请检查路径。") })
			}
		}()
	}
	var stop *walk.PushButton
	var maintenance *walk.Composite
	var permissions, footer, diagnostics *walk.Composite
	busy := func(on bool) {
		maintenance.SetEnabled(!on)
		permissions.SetEnabled(!on)
		footer.SetEnabled(!on)
		diagnostics.SetEnabled(!on)
		stop.SetVisible(on && !c.writing)
		if on && !c.writing {
			stop.SetFocus()
		} else {
			status.SetFocus()
		}
	}
	selectedClients := func() []string {
		var names []string
		for i, b := range boxes {
			if b.Checked() {
				names = append(names, setup.Clients[i])
			}
		}
		return names
	}
	var onlineClient *walk.ComboBox
	onlineNames := []string{"workbuddy", "codex", "claude", "claude-desktop"}
	onlineAction := func(rollback bool) func() {
		return func() {
			idx := onlineClient.CurrentIndex()
			if idx < 0 {
				refresh("请先选择要更新的客户端。")
				return
			}
			name := onlineNames[idx]
			if rollback && !confirm("仅回退 "+name+" 的 SAP MCP 到上一版本？") {
				return
			}
			c.start("正在检查 "+name+" 的版本", 30, rollback, func(ctx context.Context) func() {
				fail := func(e error) func() { return func() { refresh(setup.MaintenanceMessage(e)) } }
				group, e := setup.ForClient(name)
				if e != nil {
					return fail(e)
				}
				v, a, e := group.Installed(name)
				if e != nil {
					return fail(e)
				}
				if v == "" {
					return func() { refresh(name + " 尚未安装 SAP MCP。") }
				}
				if rollback {
					e = group.RollbackOnline(name)
					if e != nil {
						return fail(e)
					}
					v, _, e = group.Installed(name)
					if e != nil {
						return fail(e)
					}
					return func() { refresh(name + " 已回退至 " + v + "，请在任务结束后重启客户端。") }
				}
				m, e := update.Check(ctx, true)
				if e != nil {
					return fail(e)
				}
				note := fmt.Sprintf("%s 当前版本 %s，最新稳定版 %s\r\n更新记录 · %s\r\n%s", name, v, m.Version, m.Published.Local().Format("2006-01-02"), m.Notes)
				return func() {
					// refresh starts a task, so defer it until the confirmation gate is free.
					if !update.Newer(m.Version, v) || !confirm(note+"\r\n是否立即升级？") {
						refresh(note)
						return
					}
					c.start("正在下载并校验更新", int(update.OperationTimeout.Seconds()), true, func(ctx context.Context) func() {
						if e := update.Install(ctx, name, a, v, m); e != nil {
							return fail(e)
						}
						return func() { refresh(name + " 已升级至 " + m.Version + "，请在任务结束后重启客户端。") }
					})
				}
			})
		}
	}
	runProbe := func(live bool, prefix string) {
		names := selectedClients()
		if len(names) == 0 {
			refresh("请先选择客户端。")
			return
		}

		stage := "正在执行本机自检"
		if live {
			stage = "正在检查 SAP GUI 环境"
		}
		c.start(stage, 30, false, func(ctx context.Context) func() {
			note := prefix + env.CheckClients(ctx, names, live)
			if ctx.Err() == nil {
				note += "\r\n\r\n" + setup.SystemSummary()
			}
			return func() { refresh(note) }
		})
	}
	probe := func(live bool) func() {
		return func() {
			if live && !confirm("仅检查现有 SAP 环境和登录状态，不登录或读取报表。继续吗？") {
				return
			}
			runProbe(live, "")
		}
	}
	action := func(key, label string, separate bool) func() {
		return func() {
			names := selectedClients()
			group := env
			if separate {
				if deskErr != nil {
					refresh(deskErr.Error())
					return
				}
				group = desktop
				names = []string{setup.DesktopClient}
			}
			if len(names) == 0 {
				refresh("请先选择客户端。")
				return
			}
			archIndex := arch.CurrentIndex()
			c.start("正在检查 MCP 程序完整性", 15, false, func(ctx context.Context) func() {
				var service []byte
				var err error
				choice := archIndex
				if key == "install" && choice > 0 {
					service, err = serviceBytes(arches[choice])
				}
				return func() {
					if err != nil {
						refresh("维护已停止。" + err.Error())
						return
					}
					a := archIndex
					if a < 1 && key == "install" {
						refresh("请先确认 SAP GUI 位数。64 位 Windows 也能运行 32 位 SAP GUI。不确定时请联系 IT。")
						return
					}
					detail := "请先退出相关客户端。"
					switch key {
					case "install":
						detail += "\r\n将替换同名配置并删除所选客户端中已识别的全部旧服务（含异名、禁用项）。外部程序保留。\r\n所选 SAP GUI 位数为 " + labels[a] + "。"
						if idx > 0 && idx != a {
							detail += "\r\n本机检测到 " + labels[idx] + "，与所选位数不同。未核实请选「否」并联系 IT。"
						}
					case "uninstall":
						detail += "\r\n将移除所选客户端的托管配置，保留本地导出文件。"
					}
					if !confirm(label + "  " + strings.Join(names, "、") + "？\r\n" + detail) {
						return
					}
					c.start("正在"+label, 60, true, func(context.Context) func() {
						notes, err := group.Maintain(key, names, service)
						return func() {
							if err != nil {
								refresh(label + "未通过检查。\r\n" + setup.MaintenanceMessage(err))
								return
							}
							if key == "install" {
								note := "配置已更新，请重启所选客户端。工具授权请在智能体内设置。"
								refresh(note + " 本机握手和 48 项工具验证通过。\r\n" + notes)
								return
							}
							refresh(notes + label + "完成。请重新打开所选客户端并检查工具清单。")
						}
					})
				}
			})
		}
	}
	check := func(i int, title string) CheckBox {
		return CheckBox{AssignTo: &boxes[i], Text: title, Checked: false}
	}
	paper := SolidColorBrush{Color: walk.RGB(255, 255, 255)}
	mist := SolidColorBrush{Color: walk.RGB(242, 245, 249)}
	ink := walk.RGB(21, 43, 72)
	section := func(title string) Label {
		return Label{Text: title, Font: Font{Family: "Microsoft YaHei UI", PointSize: 10, Bold: true}, TextColor: ink}
	}
	inset := Margins{Left: 18, Right: 18, Top: 12, Bottom: 12}
	err := (MainWindow{Visible: false, AssignTo: &w, Title: "SAP 智能助手 V" + sap.Version + " · 管理中心", MinSize: Size{Width: 490, Height: 270}, Size: Size{Width: 785, Height: 690}, Font: Font{Family: "Microsoft YaHei UI", PointSize: 9}, Layout: VBox{MarginsZero: true, SpacingZero: true}, Children: []Widget{
		ScrollView{AssignTo: &viewport, Layout: VBox{MarginsZero: true, SpacingZero: true}, Children: []Widget{
			Composite{Background: mist, Layout: VBox{Margins: Margins{Left: 16, Top: 14, Right: 16, Bottom: 14}, Spacing: 10}, Children: []Widget{
				Composite{Background: paper, Layout: HBox{Margins: Margins{Left: 18, Right: 18, Top: 11, Bottom: 11}}, Children: []Widget{
					Label{Text: "SAP 智能助手", Font: Font{Family: "Microsoft YaHei UI", PointSize: 15, Bold: true}, TextColor: ink},
					HSpacer{}, Label{Text: "本地管理中心", TextColor: walk.RGB(87, 106, 130)},
				}},
				Composite{AssignTo: &maintenance, Background: paper, Layout: VBox{Margins: inset, Spacing: 8}, Children: []Widget{
					section("客户端与安装"),
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{ComboBox{AssignTo: &onlineClient, Model: []string{"WorkBuddy", "Codex", "Claude Code", "Claude Desktop"}, CurrentIndex: 0}, PushButton{Text: "检查更新", OnClicked: onlineAction(false)}, PushButton{Text: "回退版本", OnClicked: onlineAction(true)}, HSpacer{}}},
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{check(0, "Codex"), check(1, "WorkBuddy"), check(2, "Claude Code"), HSpacer{}}},
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{ComboBox{AssignTo: &arch, Model: labels, CurrentIndex: idx}, PushButton{MinSize: Size{Height: 32, Width: 118}, Text: "安装 / 修复", OnClicked: action("install", "安装或修复", false)}, PushButton{MinSize: Size{Height: 32, Width: 80}, Text: "卸载", OnClicked: action("uninstall", "卸载", false)}, HSpacer{}}},
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{PushButton{MinSize: Size{Height: 32}, Text: "安装 / 修复 Claude Desktop", OnClicked: action("install", "安装或修复", true)}, PushButton{MinSize: Size{Height: 32}, Text: "卸载 Desktop", OnClicked: action("uninstall", "卸载", true)}, HSpacer{}}}}},
				Composite{AssignTo: &permissions, Background: paper, Layout: VBox{Margins: inset, Spacing: 8}, Children: []Widget{
					section("查询与导出"),
					Label{Text: "工具权限由智能体客户端管理。", TextColor: walk.RGB(68, 88, 116)},
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{PushButton{MinSize: Size{Height: 32, Width: 144}, Text: "智能体权限设置", OnClicked: func() {
						c.start("正在读取客户端配置", 10, false, func(ctx context.Context) func() {
							p := loadPermissions(ctx)
							return func() { p.controller = c; p.show(w) }
						})
					}}, PushButton{MinSize: Size{Height: 32, Width: 122}, Text: "选择导出位置", OnClicked: func() {
						d := walk.FileDialog{Title: "选择本机非共享目录"}
						if ok, _ := d.ShowBrowseFolder(w); ok {
							path := d.FilePath
							c.start("正在检查并保存导出位置", 10, true, func(context.Context) func() {
								err := setup.SetExportDir(path)
								return func() {
									if err != nil {
										refresh("请选择可写的本地目录。")
										return
									}
									refresh("导出位置已更新。")
								}
							})
						}
					}}, HSpacer{}}},
				}},
				Composite{Background: paper, StretchFactor: 2, Layout: VBox{Margins: inset, Spacing: 6}, Children: []Widget{
					Composite{AssignTo: &diagnostics, Layout: HBox{MarginsZero: true, Spacing: 8}, Children: []Widget{section("连接与诊断"), HSpacer{}, PushButton{MinSize: Size{Height: 30, Width: 96}, Text: "本机自检", OnClicked: probe(false)}, PushButton{MinSize: Size{Height: 30, Width: 96}, Text: "检查 SAP", OnClicked: probe(true)}}},
					TextEdit{Background: SolidColorBrush{Color: walk.RGB(248, 250, 253)}, TextColor: ink, MinSize: Size{Height: 104}, AssignTo: &status, ReadOnly: true, VScroll: true, StretchFactor: 2}}},
				Composite{Layout: HBox{Margins: Margins{Left: 4, Right: 4}}, Children: []Widget{PushButton{MinSize: Size{Height: 32}, AssignTo: &stop, OnBoundsChanged: func() {
					if stop != nil && stop.Focused() {
						reveal(viewport, stop)
					}
				}, Text: "取消检测", Visible: false, OnClicked: func() {
					if c.cancel != nil && !c.writing {
						c.cancel()
					}
				}}}},
				Composite{AssignTo: &footer, Background: paper, Layout: Grid{Columns: 4, Margins: Margins{Left: 14, Right: 14, Top: 6, Bottom: 6}, Spacing: 8}, Children: []Widget{PushButton{MinSize: Size{Height: 32}, Text: "最近导出", OnClicked: func() {
					c.start("正在读取导出记录", 10, false, func(context.Context) func() { return prepareExports(w, open) })
				}}, PushButton{MinSize: Size{Height: 32}, Text: "操作记录", OnClicked: func() { p := filepath.Join(env.Root, "audit"); go func() { os.MkdirAll(p, 0700); open(p) }() }}, PushButton{MinSize: Size{Height: 32}, Text: "诊断包", OnClicked: func() {
					c.start("正在收集诊断信息", 30, false, func(context.Context) func() {
						report := env.SupportPreview()
						return func() {
							if !confirm("以下是诊断包的全部内容。仅保存到本机，不会上传。\r\n\r\n" + report.Text() + "\r\n\r\n保存诊断包？") {
								return
							}
							c.start("正在保存诊断包", 30, true, func(context.Context) func() {
								p, err := report.Save(env.Root)
								return func() {
									if err != nil {
										refresh("无法保存诊断包，请检查个人目录权限及磁盘空间。")
										return
									}
									refresh("已保存诊断包，请按公司规定分享。\r\n" + p)
								}
							})
						}
					})
				}}, PushButton{MinSize: Size{Height: 32}, Text: "离线手册", OnClicked: func() {
					c.start("正在校验手册", 15, false, func(context.Context) func() {
						p, err := manual(env.Root)
						return func() {
							if err != nil {
								refresh(err.Error())
								return
							}
							open(p)
						}
					})
				}}}},
			}}}}}}).Create()
	if err != nil {
		if smoke {
			os.Exit(2)
		}
		walk.MsgBox(nil, "管理中心", "界面初始化失败，请重新获取管理中心。", walk.MsgBoxIconError)
		return
	}
	status.SetText("正在读取客户端配置…")
	if smoke {
		if w.Handle() == 0 || status.Text() == "" || arch.CurrentIndex() < 0 || boxes[2] == nil {
			os.Exit(3)
		}
		w.Dispose()
		return
	}
	styleButtons(w)
	placeCenter(w)
	followFocus(w, viewport, status)
	c.window = w
	c.status = status
	c.busy = busy
	w.Closing().Attach(c.close)
	w.Show()
	defer c.monitor(env.Root)()
	refresh("选择客户端后，点「本机自检」检查配置和连接。")
	w.Run()
}
