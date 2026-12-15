package main

import (
	"context"
	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"os"
	"os/exec"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/setup"
	"slices"
	"strings"
)

func main() {
	smoke := len(os.Args) == 2 && os.Args[1] == "--check-ui"
	var w *walk.MainWindow
	var viewport *walk.ScrollView
	var status *walk.TextEdit
	var boxes [3]*walk.CheckBox
	var arch *walk.ComboBox
	var mode *walk.Label
	env, e := setup.User()
	if e != nil {
		walk.MsgBox(nil, "初始化失败", "无法定位个人配置目录", walk.MsgBoxIconError)
		return
	}
	self, _ := os.Executable()
	base := filepath.Dir(self)
	detected := env.Detected()
	arches := []string{"请选择 SAP 位数", "386", "amd64"}
	idx := max(0, slices.Index(arches, setup.DetectArch()))
	refresh := func(note string) {
		label := "辅助查询 · 每次操作需确认"
		if sap.ReadOnly() {
			label = "只读 · 已禁用业务操作"
		}
		mode.SetText(label)
		status.SetText(note + "\r\n\r\n" + env.Summary() + "\r\n\r\n导出位置  " + sap.ExportDir())
	}
	confirm := func(msg string) bool {
		return walk.MsgBox(w, "请确认", msg, walk.MsgBoxYesNo|walk.MsgBoxDefButton2|walk.MsgBoxIconWarning) == walk.DlgCmdYes
	}
	open := func(p string) {
		if !filepath.IsAbs(p) || exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"), p).Start() != nil {
			refresh("无法打开，请检查路径。")
		}
	}
	var stop *walk.PushButton
	var maintenance *walk.GroupBox
	var permissions, footer *walk.Composite
	var cancel context.CancelFunc
	var applying bool
	busy := func(on bool) {
		maintenance.SetEnabled(!on)
		permissions.SetEnabled(!on)
		footer.SetEnabled(!on)
		stop.SetVisible(on)
		if on {
			stop.SetFocus()
		} else {
			status.SetFocus()
		}
	}
	runProbe := func(live bool, prefix string) {
		var paths []string
		for i, b := range boxes {
			if b.Checked() {
				if p := env.Program(setup.Clients[i]); p != "" && !slices.Contains(paths, p) {
					paths = append(paths, p)
				}
			}
		}
		if len(paths) == 0 {
			refresh("请选择已安装且文件完整的客户端。")
			return
		}

		ctx, end := context.WithCancel(context.Background())
		cancel = end
		busy(true)
		status.SetText(prefix + "正在检查，请稍候…")
		go func() {
			note := prefix + setup.SystemSummary()
			for _, p := range paths {
				if ctx.Err() != nil {
					break
				}
				r, err := setup.Probe(ctx, p, live)
				note += "\r\n" + r
				if err != nil {
					note += "\r\n" + err.Error()
				}
			}
			w.Synchronize(func() {
				if ctx.Err() != nil {
					note = prefix + "检测已取消。"
				}
				end()
				cancel = nil
				busy(false)
				refresh(note)
			})
		}()
	}
	probe := func(live bool) func() {
		return func() {
			if live && !confirm("仅检查现有 SAP 环境和登录状态，不登录或读取报表。继续吗？") {
				return
			}
			runProbe(live, "")
		}
	}
	action := func(key, label string) func() {
		return func() {
			var names []string
			for i, b := range boxes {
				if b.Checked() {
					names = append(names, setup.Clients[i])
				}
			}
			if len(names) == 0 {
				refresh("请先选择客户端。")
				return
			}
			a := arch.CurrentIndex()
			if a < 1 && key == "install" {
				refresh("请先确认 SAP GUI 位数，32 位选 386，64 位选 amd64。")
				return
			}
			detail := "请先退出相关客户端。"
			switch key {
			case "install":
				detail += "\r\nSAP GUI 位数为 " + arches[a] + "。"
			case "rollback":
				detail += "\r\n回退到旧版后新版保护将不再生效。"
			case "uninstall":
				detail += "\r\n将移除所选客户端的托管配置，保留本地导出文件。"
			}
			if !confirm("当前权限为" + mode.Text() + "。" + label + "  " + strings.Join(names, "、") + "？\r\n" + detail) {
				return
			}
			source := filepath.Join(base, "bin", "windows-"+arches[max(a, 0)], "sap-gui-stable.exe")
			applying = true
			w.SetEnabled(false)
			status.SetText("正在" + label + "，请稍候…")
			go func() {
				_, err := env.Apply(key, names, source)
				if err == nil && key != "uninstall" {
					err = env.Status(names)
				}
				w.Synchronize(func() {
					applying = false
					w.SetEnabled(true)
					if err != nil {
						refresh(label + "未通过检查。\r\n" + setup.MaintenanceMessage(err))
						return
					}
					if key == "install" {
						note := "配置已更新，请重启所选客户端。"
						if slices.Contains(names, "workbuddy") {
							note += "WorkBuddy 首次使用时请核对信任提示。"
						}
						runProbe(false, note+"\r\n")
						return
					}
					refresh(label + "完成。请重新打开所选客户端并检查工具清单。")
				})
			}()
		}
	}
	check := func(i int, title string) CheckBox {
		return CheckBox{AssignTo: &boxes[i], Text: title, Checked: slices.Contains(detected, setup.Clients[i])}
	}
	err := (MainWindow{Visible: false, AssignTo: &w, Title: "SAP 智能助手   ·   管理中心   " + sap.Version, MinSize: Size{Width: 490, Height: 270}, Size: Size{Width: 785, Height: 690}, Font: Font{Family: "Microsoft YaHei UI", PointSize: 9}, Layout: VBox{MarginsZero: true, SpacingZero: true}, Children: []Widget{
		ScrollView{AssignTo: &viewport, Layout: VBox{MarginsZero: true, SpacingZero: true}, Children: []Widget{
			Composite{Layout: VBox{Margins: Margins{Left: 22, Top: 12, Right: 22, Bottom: 12}, Spacing: 8}, Children: []Widget{
				Label{Text: "SAP 智能助手", Font: Font{Family: "Microsoft YaHei UI", PointSize: 16, Bold: true}, TextColor: walk.RGB(16, 78, 106)},
				Label{Text: "选择使用的客户端，确认 SAP GUI 位数后安装。安装完成后请重启客户端。"},
				GroupBox{AssignTo: &maintenance, Title: "安装与维护", Layout: VBox{}, Children: []Widget{
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{check(0, "Codex"), check(1, "WorkBuddy"), check(2, "Claude"), ComboBox{AssignTo: &arch, Model: arches, CurrentIndex: idx}}},
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{PushButton{Text: "安装 / 修复", OnClicked: action("install", "安装或修复")}, PushButton{Text: "回退上一版", OnClicked: action("rollback", "回退")}, PushButton{Text: "卸载", OnClicked: action("uninstall", "卸载")}}}}},
				Composite{AssignTo: &permissions, Layout: HBox{MarginsZero: true}, Children: []Widget{Label{AssignTo: &mode, StretchFactor: 2}, PushButton{Text: "切换权限", OnClicked: func() {
					if !confirm("切换只读与辅助查询模式？更改适用于本机当前用户的新版服务。请重启客户端刷新工具。 ") {
						return
					}
					if setup.SetReadOnly(!sap.ReadOnly()) != nil {
						refresh("无法修改模式。")
						return
					}
					refresh("已更新权限。")
				}}, PushButton{Text: "选择导出位置", OnClicked: func() {
					d := walk.FileDialog{Title: "选择本机非共享目录"}
					if ok, _ := d.ShowBrowseFolder(w); ok {
						if setup.SetExportDir(d.FilePath) != nil {
							refresh("请选择可写的本地目录。")
							return
						}
						refresh("导出位置已更新。")
					}
				}}}},
				TextEdit{MinSize: Size{Height: 104}, AssignTo: &status, ReadOnly: true, VScroll: true, StretchFactor: 2},
				PushButton{AssignTo: &stop, OnBoundsChanged: func() {
					if stop != nil && stop.Focused() {
						reveal(viewport, stop)
					}
				}, Text: "取消检测", Visible: false, OnClicked: func() {
					if cancel != nil {
						cancel()
					}
				}},
				Composite{AssignTo: &footer, Layout: Grid{Columns: 3, MarginsZero: true}, Children: []Widget{PushButton{Text: "本机自检", OnClicked: probe(false)}, PushButton{Text: "检查 SAP", OnClicked: probe(true)}, PushButton{Text: "导出目录", OnClicked: func() {
					p := sap.ExportDir()
					if os.MkdirAll(p, 0700) == nil {
						open(p)
					}
				}}, PushButton{Text: "操作记录", OnClicked: func() { p := filepath.Join(env.Root, "audit"); os.MkdirAll(p, 0700); open(p) }}, PushButton{Text: "诊断包", OnClicked: func() {
					report := env.SupportPreview()
					if !confirm("以下是诊断包的全部内容。仅保存到本机，不会上传。\r\n\r\n" + report.Text() + "\r\n\r\n保存诊断包？") {
						return
					}
					p, err := report.Save(env.Root)
					if err != nil {
						refresh("无法保存诊断包，请检查个人目录权限及磁盘空间。")
						return
					}
					refresh("已保存诊断包，请按公司规定分享。\r\n" + p)
				}}, PushButton{Text: "离线手册", OnClicked: func() { open(filepath.Join(base, "使用手册.html")) }}}},
			}}}}}}).Create()
	if err != nil {
		if smoke {
			os.Exit(2)
		}
		walk.MsgBox(nil, "管理中心", "界面初始化失败，请检查完整解压包。", walk.MsgBoxIconError)
		return
	}
	refresh("本机配置概览   ·   自检仅验证所选程序的 MCP 通信。")
	if smoke {
		if w.Handle() == 0 || status.Text() == "" || mode.Text() == "" || arch.CurrentIndex() < 0 || boxes[2] == nil {
			os.Exit(3)
		}
		w.Dispose()
		return
	}
	placeCenter(w)
	followFocus(viewport, viewport)
	w.Show()
	w.Closing().Attach(func(prevent *bool, _ walk.CloseReason) {
		if applying {
			*prevent = true
			return
		}
		if cancel != nil {
			cancel()
			*prevent = true
		}
	})
	w.Run()
}
