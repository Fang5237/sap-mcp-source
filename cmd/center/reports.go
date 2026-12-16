package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"os"
	"os/exec"
	"reflect"
	"sap-gui-stable/internal/sap"
	"slices"
	"strings"
	"time"
)

func reportDialog(w *walk.MainWindow) {
	rules, err := sap.ReportRules()
	if err != nil {
		walk.MsgBox(w, "报表查询规则", "清单损坏或无法读取，无法使用报表核验规则。请检查 query-reports.json。工具授权仍由智能体管理。", walk.MsgBoxIconWarning)
		return
	}
	var d *walk.Dialog
	var list *walk.ListBox
	var sys, client, code *walk.LineEdit
	var closeBtn, toggle, remove *walk.PushButton
	var hint *walk.Label
	alert := func(s string) { walk.MsgBox(d, "报表查询规则", s, walk.MsgBoxIconWarning) }
	ask := func(s string) bool {
		return walk.MsgBox(d, "确认查询范围", s, walk.MsgBoxYesNo|walk.MsgBoxDefButton2|walk.MsgBoxIconWarning) == walk.DlgCmdYes
	}
	selection := func() {
		list.Invalidate()
		i := list.CurrentIndex()
		ok := i >= 0 && i < len(rules)
		toggle.SetEnabled(ok)
		remove.SetEnabled(ok)
		if ok && rules[i].Disabled {
			toggle.SetText("启用")
		} else {
			toggle.SetText("停用")
		}
	}
	rows := &reportRows{dpi: w.DPI(), list: &list}
	refresh := func(idx int) {
		rows.values = nil
		items := []string{}
		for _, r := range rules {
			status := "已启用"
			if r.Disabled {
				status = "已停用"
			}
			scope := "手动添加"
			if r.Program != "" {
				scope = fmt.Sprintf("%s · %d 个筛选框", r.Program, len(r.Fields))
			}
			rows.values = append(rows.values, [3]string{status, r.Key(), scope})
			items = append(items, status+"     "+r.Key()+"     "+scope)
		}
		list.SetModel(items)
		if len(items) > 0 {
			list.SetCurrentIndex(min(max(idx, 0), len(items)-1))
		}
		selection()
		if len(items) == 0 {
			hint.SetText("还没有报表。可识别当前页面，或输入事务码后直接启用。")
			return
		}
		hint.SetText(fmt.Sprintf("共 %d 条  ·  更改立即生效，只读模式下不执行查询操作。", len(items)))
	}
	save := func(next []sap.ReportRule, idx int) {
		old, e := sap.ReportRules()
		if e != nil || !reflect.DeepEqual(old, rules) {
			alert("清单已变化，请关闭后重开。")
			return
		}
		if sap.SaveReportRules(next) != nil {
			alert("保存失败，原清单未变。请检查个人目录权限。")
			return
		}
		rules = next
		refresh(idx)
	}
	add := func(r sap.ReportRule) {
		if !r.Valid() {
			alert("请填写三位系统标识、三位数字客户端和单个事务码。请勿输入 /n、/o 或组合命令。")
			return
		}
		idx := slices.IndexFunc(rules, func(v sap.ReportRule) bool { return v.Key() == r.Key() })
		scope := "标准筛选页 1000"
		if r.Program != "" {
			scope = fmt.Sprintf("程序 %s，屏幕 1000，%d 个筛选框", r.Program, len(r.Fields))
		}
		if idx >= 0 {
			scope += "。将替换同名规则"
		}
		if !ask(r.Key() + "  ·  " + scope + "\n\n请确认此事务仅用于查询，进入和执行 F8 均不会写入业务数据。系统无法判断自定义程序的后台行为。\n\n保存后，用于本机当前用户的查询页面识别、筛选条件核对和控件检查。工具授权继续由各智能体管理。确定启用？") {
			return
		}
		next := slices.Clone(rules)
		if idx < 0 {
			idx = len(next)
			next = append(next, r)
		} else {
			next[idx] = r
		}
		save(next, idx)
	}
	inspect := func() {
		self, _ := os.Executable()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		out, e := exec.CommandContext(ctx, self, "--inspect-report").Output()
		var r sap.ReportRule
		if e != nil || json.Unmarshal(out, &r) != nil || !r.Valid() || r.Program == "" {
			alert("请在 SAP 只保留一个空闲的已登录会话，打开带 F8 的标准筛选页。若助手已绑定，请先让它断开绑定。也可手动添加事务码。")
			return
		}
		add(r)
	}
	manual := func() {
		norm := func(x *walk.LineEdit) string { return strings.ToUpper(strings.TrimSpace(x.Text())) }
		add(sap.ReportRule{System: norm(sys), Client: norm(client), Code: norm(code)})
	}
	change := func(del bool) {
		i := list.CurrentIndex()
		if i < 0 || i >= len(rules) {
			return
		}
		next := slices.Clone(rules)
		if del {
			if !ask("删除 " + rules[i].Key() + " 的报表查询规则？") {
				return
			}
			next = slices.Delete(next, i, i+1)
		} else if next[i].Disabled {
			r := next[i]
			r.Disabled = false
			add(r)
			return
		} else {
			next[i].Disabled = true
		}
		save(next, i)
	}
	err = (Dialog{AssignTo: &d, Title: "报表查询规则", Background: SolidColorBrush{Color: walk.RGB(255, 255, 255)}, MinSize: Size{Width: 530, Height: 400}, Size: Size{Width: 620, Height: 478}, Font: Font{Family: "Microsoft YaHei UI", PointSize: 9}, CancelButton: &closeBtn, Layout: VBox{Margins: Margins{Left: 18, Right: 18, Top: 16, Bottom: 16}, Spacing: 10}, Children: []Widget{
		Label{Text: "报表查询规则", Font: Font{Family: "Microsoft YaHei UI", PointSize: 13, Bold: true}, TextColor: walk.RGB(21, 43, 72)},
		Label{TextColor: walk.RGB(68, 88, 116), Text: "规则用于识别查询页面和核对条件。工具的拒绝、询问和完全允许均由智能体管理。"},
		Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{PushButton{MinSize: Size{Height: 32, Width: 86}, Text: "添加当前报表", OnClicked: inspect}, Label{TextColor: walk.RGB(83, 105, 131), Text: "在 SAP 打开筛选页后添加，仅识别页面结构。"}, HSpacer{}}},
		Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{Label{Text: "系统"}, LineEdit{MinSize: Size{Height: 28}, Background: SolidColorBrush{Color: walk.RGB(248, 250, 253)}, AssignTo: &sys, CueBanner: "如 DEV", MaxSize: Size{Width: 76}}, Label{Text: "客户端"}, LineEdit{MinSize: Size{Height: 28}, Background: SolidColorBrush{Color: walk.RGB(248, 250, 253)}, AssignTo: &client, CueBanner: "如 600", MaxSize: Size{Width: 76}}, Label{Text: "事务码"}, LineEdit{MinSize: Size{Height: 28}, Background: SolidColorBrush{Color: walk.RGB(248, 250, 253)}, AssignTo: &code, CueBanner: "如 ZDEMO01"}, PushButton{MinSize: Size{Height: 32, Width: 86}, Text: "手动添加", OnClicked: manual}}},
		Label{Text: "已添加的报表", Font: Font{Family: "Microsoft YaHei UI", PointSize: 10, Bold: true}, TextColor: walk.RGB(21, 43, 72)}, ListBox{Model: []string{}, Background: SolidColorBrush{Color: walk.RGB(248, 250, 253)}, AssignTo: &list, MinSize: Size{Height: 106}}, Label{AssignTo: &hint, TextColor: walk.RGB(68, 88, 116)},
		Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{PushButton{MinSize: Size{Height: 32, Width: 86}, AssignTo: &toggle, Text: "停用", OnClicked: func() { change(false) }}, PushButton{MinSize: Size{Height: 32, Width: 86}, AssignTo: &remove, Text: "删除", OnClicked: func() { change(true) }}, HSpacer{}, PushButton{MinSize: Size{Height: 32, Width: 86}, AssignTo: &closeBtn, Text: "关闭", OnClicked: func() { d.Cancel() }}}},
	}}).Create(w)
	if err != nil {
		walk.MsgBox(w, "报表查询规则", "无法打开清单。", walk.MsgBoxIconError)
		return
	}
	rows.attach()
	list.CurrentIndexChanged().Attach(selection)
	refresh(0)
	styleButtons(d)
	d.Run()
}
