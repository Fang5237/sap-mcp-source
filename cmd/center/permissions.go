package main

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"github.com/lxn/win"
	"sap-gui-stable/internal/permissions"
	"sap-gui-stable/internal/sap"
)

type permissionRow struct {
	tool    permissions.Tool
	box     *walk.Composite
	label   *walk.Label
	buttons [4]*walk.RadioButton
}

type permissionWindow struct {
	controller                 *controller
	dialog                     *walk.Dialog
	tabs                       *walk.TabWidget
	outer, list                *walk.ScrollView
	search                     *walk.LineEdit
	group, mode, preset, batch *walk.ComboBox
	onlyChanged, sync          *walk.CheckBox
	targets                    [3]*walk.CheckBox
	status                     *walk.TextEdit
	summary                    *walk.Label
	path                       *walk.LineEdit
	save                       *walk.PushButton
	rows                       []*permissionRow
	drafts                     [3]*permissionDraft
	loadErrors                 [3]error
	groups                     []string
	ready, working             bool
}

func loadPermissions(ctx context.Context) *permissionWindow {
	p := &permissionWindow{groups: []string{"全部分类", "基础查询", "数据读取", "报表操作", "界面交互", "系统管理"}}
	read := permissions.Reader(ctx)
	for i := range permissionClients {
		p.loadUsing(i, read)
	}
	return p
}
func (p *permissionWindow) show(owner *walk.MainWindow) {
	if err := p.create(owner); err != nil {
		walk.MsgBox(owner, "智能体权限设置", "无法打开权限设置窗口。", walk.MsgBoxIconError)
		return
	}
	defer p.dialog.Dispose()
	p.ready = true
	p.refreshClient("")
	styleButtons(p.dialog)
	p.dialog.Starting().Attach(func() { fitPermissionDialog(p.dialog) })
	watchFocus(p.outer, func(child walk.Widget) { reveal(p.outer, child) })
	watchFocus(p.list, func(child walk.Widget) { reveal(p.list, child) })
	p.dialog.Closing().Attach(func(prevent *bool, _ walk.CloseReason) {
		if p.working {
			*prevent = true
			return
		}
		for _, draft := range p.drafts {
			if draft != nil && len(draft.changes) > 0 {
				*prevent = walk.MsgBox(p.dialog, "尚未保存", "仍有未保存的权限修改。关闭并放弃这些修改？", walk.MsgBoxYesNo|walk.MsgBoxDefButton2|walk.MsgBoxIconQuestion) != walk.DlgCmdYes
				return
			}
		}
	})
	p.dialog.Run()
}

func (p *permissionWindow) load(i int) {
	p.loadUsing(i, permissions.Load)
}
func (p *permissionWindow) loadUsing(i int, read func(string) (*permissions.Snapshot, error)) {
	snapshot, err := read(permissionClients[i])
	p.loadErrors[i] = err
	if snapshot == nil {
		snapshot = &permissions.Snapshot{Client: permissionClients[i]}
	}
	p.drafts[i] = newPermissionDraft(snapshot)
}

func (p *permissionWindow) current() *permissionDraft { return p.drafts[p.tabs.CurrentIndex()] }

func (p *permissionWindow) create(owner walk.Form) error {
	ink := walk.RGB(21, 43, 72)
	paper := SolidColorBrush{Color: walk.RGB(255, 255, 255)}
	var closeButton *walk.PushButton
	var rows []Widget
	for _, tool := range permissions.Catalog() {
		row := &permissionRow{tool: tool}
		widgets := []Widget{Label{AssignTo: &row.label, TextAlignment: AlignNear, Text: tool.Label, ToolTipText: tool.Name + "\r\n" + tool.Description, MinSize: Size{Width: 230}, StretchFactor: 1}}
		for i, mode := range permissionModes {
			widgets = append(widgets, RadioButton{AssignTo: &row.buttons[i], Name: "permission-" + tool.Name + "-" + string(mode), Text: permissionModeLabels[i], ToolTipText: tool.Label + " · " + permissionModeLabels[i] + "\r\n" + tool.Name, MinSize: Size{Width: 78}, MaxSize: Size{Width: 78}, OnClicked: func() {
				if p.ready && !p.working {
					p.current().set(tool.Name, mode)
					p.filter()
				}
			}})
		}
		rows = append(rows, Composite{AssignTo: &row.box, MinSize: Size{Height: 32}, Layout: HBox{Margins: Margins{Left: 8, Right: 8, Top: 3, Bottom: 3}, Spacing: 4}, Children: widgets})
		p.rows = append(p.rows, row)
	}
	clients := []TabPage{}
	for _, label := range permissionClientLabels {
		clients = append(clients, TabPage{Title: label, Layout: VBox{MarginsZero: true}})
	}
	var syncTargets []Widget
	for i, label := range permissionClientLabels {
		syncTargets = append(syncTargets, CheckBox{AssignTo: &p.targets[i], Text: label, Enabled: false, OnCheckedChanged: p.filter})
	}
	syncTargets = append(syncTargets, HSpacer{})
	syncTargets = append([]Widget{CheckBox{AssignTo: &p.sync, Text: "同步至其他客户端", OnCheckedChanged: func() {
		if p.ready {
			p.updateTargets()
		}
	}}}, syncTargets...)
	return (Dialog{AssignTo: &p.dialog, Title: "SAP 智能助手 V" + sap.Version + " · 智能体权限设置", MinSize: Size{Width: 650, Height: 360}, Size: Size{Width: 910, Height: 720}, Font: Font{Family: "Microsoft YaHei UI", PointSize: 9}, Background: paper, Layout: VBox{MarginsZero: true, SpacingZero: true}, CancelButton: &closeButton, Children: p.widgets(ink, paper, clients, rows, syncTargets, &closeButton)}).Create(owner)
}

func (p *permissionWindow) widgets(ink walk.Color, paper Brush, clients []TabPage, rows, syncTargets []Widget, closeButton **walk.PushButton) []Widget {
	return []Widget{ScrollView{AssignTo: &p.outer, Background: paper, Layout: VBox{Margins: Margins{Left: 18, Right: 18, Top: 14, Bottom: 14}, Spacing: 10}, Children: []Widget{
		Label{Text: "智能体权限设置", Font: Font{Family: "Microsoft YaHei UI", PointSize: 15, Bold: true}, TextColor: ink},
		Label{Text: "管理 SAP 工具的客户端原生权限。首次打开保留现有设置。", TextColor: walk.RGB(72, 91, 116)},
		TabWidget{AssignTo: &p.tabs, Pages: clients, MinSize: Size{Height: 39}, MaxSize: Size{Height: 39}, OnCurrentIndexChanged: func() {
			if p.ready {
				p.refreshClient("")
			}
		}},
		LineEdit{AssignTo: &p.path, Name: "permission-config-path", ReadOnly: true, ToolTipText: "当前客户端权限配置位置"},
		TextEdit{AssignTo: &p.status, Name: "permission-status", ReadOnly: true, VScroll: true, MinSize: Size{Height: 58}, MaxSize: Size{Height: 78}, Background: SolidColorBrush{Color: walk.RGB(243, 247, 253)}},
		Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
			Label{Text: "权限方案"}, ComboBox{AssignTo: &p.preset, Name: "permission-preset", Model: []string{"自定义配置", "推荐配置", "查询优先", "严格只读", "跟随客户端"}, CurrentIndex: 0, MinSize: Size{Width: 112}},
			PushButton{Text: "应用方案", OnClicked: p.applyPreset}, HSpacer{}, PushButton{Text: "重新读取", OnClicked: p.reload}, PushButton{Text: "恢复上次配置", OnClicked: p.restore},
		}},
		Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
			LineEdit{AssignTo: &p.search, Name: "permission-search", CueBanner: "搜索中文名称、工具名或说明", MinSize: Size{Width: 180}, StretchFactor: 1, OnTextChanged: p.filter},
			ComboBox{AssignTo: &p.group, Name: "permission-group", Model: p.groups, CurrentIndex: 0, MinSize: Size{Width: 96}, OnCurrentIndexChanged: p.filter},
			ComboBox{AssignTo: &p.mode, Name: "permission-filter", Model: append([]string{"全部权限"}, permissionModeLabels...), CurrentIndex: 0, MinSize: Size{Width: 96}, OnCurrentIndexChanged: p.filter},
			CheckBox{AssignTo: &p.onlyChanged, Name: "permission-only-changed", Text: "仅看修改", OnCheckedChanged: p.filter},
		}},
		Composite{Layout: HBox{Margins: Margins{Left: 8, Right: 8}}, Children: []Widget{Label{Text: "工具名称 · 悬停查看说明", TextAlignment: AlignNear, StretchFactor: 1, MinSize: Size{Width: 230}}, Label{Text: "跟随默认", MinSize: Size{Width: 78}, MaxSize: Size{Width: 78}}, Label{Text: "允许", MinSize: Size{Width: 78}, MaxSize: Size{Width: 78}}, Label{Text: "询问", MinSize: Size{Width: 78}, MaxSize: Size{Width: 78}}, Label{Text: "拒绝", MinSize: Size{Width: 78}, MaxSize: Size{Width: 78}}}},
		ScrollView{AssignTo: &p.list, Name: "permission-tools", Background: paper, MinSize: Size{Height: 64}, StretchFactor: 2, Layout: VBox{MarginsZero: true, SpacingZero: true}, Children: rows},
		Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{Label{AssignTo: &p.summary, Text: "正在读取权限…", StretchFactor: 1}, ComboBox{AssignTo: &p.batch, Name: "permission-batch-mode", Model: permissionModeLabels, CurrentIndex: 2, MinSize: Size{Width: 96}, MaxSize: Size{Width: 112}}, PushButton{Text: "设置可见项", MinSize: Size{Width: 118}, MaxSize: Size{Width: 118}, OnClicked: p.applyVisible}}},
		Composite{Layout: HBox{MarginsZero: true}, Children: syncTargets},
		Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{PushButton{Text: "恢复默认", OnClicked: func() { p.setModes(permissions.Preset("跟随客户端")) }}, PushButton{Text: "查看修改详情", OnClicked: p.preview}, HSpacer{}, PushButton{AssignTo: closeButton, Text: "关闭", OnClicked: func() { p.dialog.Cancel() }}, PushButton{AssignTo: &p.save, Text: "保存并应用", OnClicked: p.apply}}},
	}}}
}

func (p *permissionWindow) refreshClient(note string) {
	i := p.tabs.CurrentIndex()
	draft := p.current()
	p.path.SetText(draft.snapshot.Path)
	text := draft.snapshot.Status
	if p.loadErrors[i] != nil {
		text = "读取配置失败。" + p.loadErrors[i].Error()
	}
	if !draft.snapshot.Installed {
		text += "\r\n请先在管理中心完成此客户端的安装 / 修复。"
	}
	text += "\r\n" + permissions.Guidance(permissionClients[i])
	if note != "" {
		text = note + "\r\n\r\n" + text
	}
	for name, warning := range draft.snapshot.Warnings {
		if name == "*" || name == "" {
			text += "\r\n" + warning
		}
	}
	p.status.SetText(text)
	for _, row := range p.rows {
		name := row.tool.Label
		if draft.snapshot.Warnings[row.tool.Name] != "" {
			name += "  ⚠"
		}
		row.label.SetText(name)
		row.label.SetToolTipText(row.tool.Name + "\r\n" + row.tool.Description + "\r\n" + draft.snapshot.Warnings[row.tool.Name])
		row.box.SetEnabled(draft.snapshot.Installed && p.loadErrors[i] == nil)
		for k, mode := range permissionModes {
			row.buttons[k].SetChecked(mode == draft.mode(row.tool.Name))
		}
	}
	p.preset.SetCurrentIndex(0)
	p.updateTargets()
	p.filter()
}

func (p *permissionWindow) updateTargets() {
	for i, target := range p.targets {
		current := i == p.tabs.CurrentIndex()
		available := p.drafts[i].snapshot.Installed && p.loadErrors[i] == nil && !current
		target.SetEnabled(p.sync.Checked() && available)
		if current || !available {
			target.SetChecked(false)
		}
	}
	p.filter()
}

func (p *permissionWindow) filter() {
	if !p.ready {
		return
	}
	group := ""
	if i := p.group.CurrentIndex(); i > 0 {
		group = p.groups[i]
	}
	mode := permissions.Mode("")
	if i := p.mode.CurrentIndex(); i > 0 {
		mode = permissionModes[i-1]
	}
	visible := 0
	p.list.SetSuspended(true)
	for _, row := range p.rows {
		show := permissionMatches(row.tool, p.current(), p.search.Text(), group, mode, p.onlyChanged.Checked())
		label := row.tool.Label
		if p.current().snapshot.Warnings[row.tool.Name] != "" {
			label += "  ⚠"
		}
		if _, changed := p.current().changes[row.tool.Name]; changed {
			label += "  · 已修改"
		}
		row.label.SetText(label)
		row.box.SetVisible(show)
		if show {
			visible++
		}
	}
	p.list.SetSuspended(false)
	p.updatePreset()
	total := 0
	for _, draft := range p.drafts {
		total += len(draft.changes)
	}
	p.summary.SetText(fmt.Sprintf("显示 %d / %d 项 · 当前修改 %d 项 · 总计 %d 项", visible, len(p.rows), len(p.current().changes), total))
	p.save.SetEnabled(len(p.pendingChanges()) > 0 && p.current().snapshot.Installed && p.loadErrors[p.tabs.CurrentIndex()] == nil && !p.working)
}

func (p *permissionWindow) updatePreset() {
	index := 0
	for i, name := range []string{"推荐配置", "查询优先", "严格只读", "跟随客户端"} {
		match := true
		for tool, mode := range permissions.Preset(name) {
			if p.current().mode(tool) != mode {
				match = false
				break
			}
		}
		if match {
			index = i + 1
			break
		}
	}
	p.preset.SetCurrentIndex(index)
}

func (p *permissionWindow) setModes(modes map[string]permissions.Mode) {
	if !p.ready || p.working || !p.current().snapshot.Installed {
		return
	}
	for name, mode := range modes {
		p.current().set(name, mode)
	}
	p.refreshClient("修改尚未保存，请核对后点击保存并应用。")
}

func (p *permissionWindow) applyPreset() {
	if i := p.preset.CurrentIndex(); i > 0 {
		names := []string{"", "推荐配置", "查询优先", "严格只读", "跟随客户端"}
		p.setModes(permissions.Preset(names[i]))
	}
}

func (p *permissionWindow) applyVisible() {
	if p.batch.CurrentIndex() < 0 {
		return
	}
	modes := map[string]permissions.Mode{}
	for _, row := range p.rows {
		if row.box.Visible() {
			modes[row.tool.Name] = permissionModes[p.batch.CurrentIndex()]
		}
	}
	p.setModes(modes)
}

func (p *permissionWindow) selected() []*permissionDraft {
	selected := []*permissionDraft{p.current()}
	if p.sync.Checked() {
		for i, target := range p.targets {
			if target.Enabled() && target.Checked() {
				selected = append(selected, p.drafts[i])
			}
		}
	}
	return selected
}

func (p *permissionWindow) pendingChanges() map[string]permissions.Mode {
	changes := make(map[string]permissions.Mode, len(p.current().changes))
	for name, mode := range p.current().changes {
		changes[name] = mode
	}
	if len(p.selected()) > 1 {
		for _, tool := range permissions.Catalog() {
			changes[tool.Name] = p.current().mode(tool.Name)
		}
	}
	return changes
}

func (p *permissionWindow) previewText() string {
	var text strings.Builder
	if len(p.selected()) > 1 {
		text.WriteString("同步将用当前客户端的全部 SAP 工具权限方案覆盖目标客户端的对应规则及未保存修改。\r\n\r\n")
	}
	for _, draft := range p.selected() {
		text.WriteString(permissionPreview(draft, p.pendingChanges(), permissions.Catalog()))
		text.WriteString("\r\n")
	}
	text.WriteString("保存后会回读验证配置。当前运行中的客户端是否采用新权限，按各客户端提示处理。")
	return text.String()
}

func (p *permissionWindow) preview() {
	permissionTextDialog(p.dialog, "权限修改详情", p.previewText(), false)
}

func (p *permissionWindow) apply() {
	if p.working || len(p.pendingChanges()) == 0 {
		return
	}
	if !permissionTextDialog(p.dialog, "确认权限修改", p.previewText(), true) {
		return
	}
	selected := p.selected()
	snapshots := make([]*permissions.Snapshot, len(selected))
	for i, draft := range selected {
		snapshots[i] = draft.snapshot
	}
	changes := p.pendingChanges()
	finish := p.beginOperation("正在保存客户端配置")
	go func() {
		err := permissions.Apply(snapshots, changes)
		var fresh *permissionWindow
		if err == nil {
			fresh = loadPermissions(context.Background())
		}
		p.dialog.Synchronize(func() {
			finish()
			p.working = false
			p.dialog.SetEnabled(true)
			if err != nil {
				p.status.SetText("保存未完成。" + err.Error())
				return
			}
			var notes []string
			for _, draft := range selected {
				for i, client := range permissionClients {
					if client != draft.snapshot.Client {
						continue
					}
					left := make(map[string]permissions.Mode)
					for name, mode := range draft.changes {
						if _, saved := changes[name]; !saved {
							left[name] = mode
						}
					}
					p.drafts[i], p.loadErrors[i] = fresh.drafts[i], fresh.loadErrors[i]
					if p.loadErrors[i] != nil || !p.drafts[i].snapshot.Installed {
						notes = append(notes, permissionClientLabels[i]+"  已写入，无法刷新当前配置，请重新读取。")
						continue
					}
					for name, mode := range left {
						p.drafts[i].set(name, mode)
					}
					notes = append(notes, permissionClientLabels[i]+"  配置已保存并回读核验。"+permissions.Guidance(client))
				}
			}
			p.refreshClient(strings.Join(notes, "\r\n"))
		})
	}()
}

func (p *permissionWindow) reload() {
	if p.working {
		return
	}
	if len(p.current().changes) > 0 && walk.MsgBox(p.dialog, "重新读取", "放弃当前客户端尚未保存的修改，重新读取配置？", walk.MsgBoxYesNo|walk.MsgBoxDefButton2|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
		return
	}
	i := p.tabs.CurrentIndex()
	finish := p.beginOperation("正在重新读取客户端配置")
	go func() {
		fresh := new(permissionWindow)
		fresh.load(i)
		p.dialog.Synchronize(func() {
			finish()
			p.drafts[i], p.loadErrors[i] = fresh.drafts[i], fresh.loadErrors[i]
			p.working = false
			p.dialog.SetEnabled(true)
			p.refreshClient("已重新读取当前文件。")
		})
	}()
}

func (p *permissionWindow) restore() {
	if p.working || !p.current().snapshot.Installed {
		return
	}
	if walk.MsgBox(p.dialog, "恢复上次配置", "恢复此客户端上一次权限修改前的配置？当前尚未保存的修改将被放弃。", walk.MsgBoxYesNo|walk.MsgBoxDefButton2|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
		return
	}
	client := p.current().snapshot.Client
	i := p.tabs.CurrentIndex()
	finish := p.beginOperation("正在恢复客户端配置")
	go func() {
		err := permissions.Restore(client)
		fresh := new(permissionWindow)
		if err == nil {
			fresh.load(i)
		}
		p.dialog.Synchronize(func() {
			finish()
			p.working = false
			p.dialog.SetEnabled(true)
			if err != nil {
				p.status.SetText("恢复未完成。" + err.Error())
				return
			}
			p.drafts[i], p.loadErrors[i] = fresh.drafts[i], fresh.loadErrors[i]
			p.refreshClient("已恢复上一次权限配置。")
		})
	}()
}

func permissionTextDialog(owner walk.Form, title, text string, confirm bool) bool {
	var d *walk.Dialog
	var closeButton *walk.PushButton
	buttons := []Widget{HSpacer{}, PushButton{AssignTo: &closeButton, Text: "取消", OnClicked: func() { d.Cancel() }}}
	if confirm {
		buttons = append(buttons, PushButton{Text: "确认保存", OnClicked: func() { d.Accept() }})
	}
	if err := (Dialog{AssignTo: &d, Title: title, Size: Size{Width: 720, Height: 520}, MinSize: Size{Width: 500, Height: 300}, Font: Font{Family: "Microsoft YaHei UI", PointSize: 9}, Layout: VBox{}, CancelButton: &closeButton, Children: []Widget{TextEdit{Text: text, ReadOnly: true, VScroll: true, StretchFactor: 1}, Composite{Layout: HBox{}, Children: buttons}}}).Create(owner); err != nil {
		return false
	}
	defer d.Dispose()
	styleButtons(d)
	d.Starting().Attach(func() { fitPermissionDialog(d) })
	return d.Run() == walk.DlgCmdOK
}

func fitPermissionDialog(d *walk.Dialog) {
	var info win.MONITORINFO
	info.CbSize = uint32(unsafe.Sizeof(info))
	if win.GetMonitorInfo(win.MonitorFromWindow(d.Handle(), win.MONITOR_DEFAULTTONEAREST), &info) {
		a := info.RcWork
		s := d.BoundsPixels()
		width, height := 720, 520
		if strings.Contains(d.Title(), "智能体权限设置") {
			width, height = 910, 720
		}
		s.Width = d.IntFrom96DPI(width)
		s.Height = d.IntFrom96DPI(height)
		s.Width = min(s.Width, int(a.Right-a.Left))
		s.Height = min(s.Height, int(a.Bottom-a.Top))
		s.X = int(a.Left) + (int(a.Right-a.Left)-s.Width)/2
		s.Y = int(a.Top) + (int(a.Bottom-a.Top)-s.Height)/2
		d.SetBoundsPixels(s)
	}
}

func (p *permissionWindow) beginOperation(stage string) func() {
	p.working = true
	p.dialog.SetEnabled(false)
	p.status.SetText(stage + "…")
	start := time.Now()
	p.controller.record("start %s", stage)
	active := true
	notice := func(delay time.Duration, msg string) *time.Timer {
		return time.AfterFunc(delay, func() {
			p.controller.queue(func() {
				if active {
					p.status.SetText(stage + msg)
				}
			})
		})
	}
	slow := notice(3*time.Second, "，已等待 3 秒，请稍候…")
	late := notice(10*time.Second, "耗时较长，请检查文件访问权限，等待完成后再操作。")
	return func() {
		active = false
		slow.Stop()
		late.Stop()
		p.controller.record("finish %s duration=%s", stage, time.Since(start))
	}
}
