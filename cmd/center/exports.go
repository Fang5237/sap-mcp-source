package main

import (
	"fmt"
	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"os"
	"path/filepath"
	"sap-gui-stable/internal/sap"
)

func prepareExports(w *walk.MainWindow, open func(string)) func() {
	var d *walk.Dialog
	var list *walk.ListBox
	var closeButton *walk.PushButton
	records := sap.RecentExports()
	rows := []string{}
	states := map[string]string{"completed": "已导出", "unavailable": "文件不可用", "interrupted": "已中断", "running": "进行中", "failed": "失败", "cancelled": "已取消"}
	for _, r := range records {
		label := r.File
		if r.State == "completed" {
			if !sap.LocalDirectory(r.Directory) {
				r.State = "unavailable"
			} else if info, err := os.Lstat(filepath.Join(r.Directory, r.File)); err != nil || !info.Mode().IsRegular() {
				r.State = "unavailable"
			}
		}
		if label == "" {
			label = r.ID
		}
		rows = append(rows, fmt.Sprintf("%s    %s    %d / %d 行    %s", r.Updated.Local().Format("01-02 15:04:05"), states[r.State], r.Rows, r.Total, label))
	}
	if len(rows) == 0 {
		rows = append(rows, "暂无导出记录")
	}
	dir := sap.ExportDir()
	return func() {
		working := false
		show := func(p string) {
			if working {
				return
			}
			working = true
			go func() {
				ok := sap.LocalDirectory(p) && os.MkdirAll(p, 0700) == nil
				d.Synchronize(func() {
					working = false

					if ok {
						open(p)
					} else {
						walk.MsgBox(d, "导出目录", "目录不可用，请检查导出位置。", walk.MsgBoxIconWarning)
					}
				})
			}()
		}
		err := (Dialog{AssignTo: &d, Title: "最近导出", Background: SolidColorBrush{Color: walk.RGB(255, 255, 255)}, MinSize: Size{Width: 620, Height: 320}, Font: Font{Family: "Microsoft YaHei UI", PointSize: 9}, Layout: VBox{}, CancelButton: &closeButton, Children: []Widget{
			Label{Text: "最近导出", Font: Font{Family: "Microsoft YaHei UI", PointSize: 13, Bold: true}, TextColor: walk.RGB(21, 43, 72)}, Label{Text: "更新时间    ·    导出状态    ·    行数    ·    文件名或任务编号"},
			ListBox{AssignTo: &list, Model: rows, MinSize: Size{Height: 180}}, Composite{Layout: HBox{}, Children: []Widget{
				PushButton{Text: "打开当前目录", OnClicked: func() { show(dir) }}, PushButton{Text: "打开所选目录", OnClicked: func() {
					i := list.CurrentIndex()
					if i >= 0 && i < len(records) {
						show(records[i].Directory)
					} else {
						walk.MsgBox(d, "最近导出", "请先选择一条导出记录。", walk.MsgBoxIconInformation)
					}
				}}, HSpacer{}, PushButton{AssignTo: &closeButton, Text: "关闭", OnClicked: func() { d.Cancel() }}}}}}).Create(w)
		if err != nil {
			walk.MsgBox(w, "最近导出", "无法打开记录。", walk.MsgBoxIconError)
			return
		}
		d.Closing().Attach(func(prevent *bool, _ walk.CloseReason) { *prevent = working })
		d.Run()
	}
}
