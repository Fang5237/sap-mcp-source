package main

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/update"
)

var dialogBox = windows.NewLazySystemDLL("user32.dll").NewProc("DialogBoxIndirectParamW")
var dialogProc = windows.NewCallback(updateDialog)

const (
	detailsButton = 101
	summaryText   = 102
	notesText     = 103
)

func updateDialog(hwnd win.HWND, msg uint32, w, l uintptr) uintptr {
	switch msg {
	case win.WM_INITDIALOG:
		win.SetFocus(win.GetDlgItem(hwnd, win.IDNO))
		return 0
	case win.WM_CLOSE:
		win.EndDialog(hwnd, win.IDNO)
	case win.WM_COMMAND:
		switch uint16(w) {
		case win.IDYES:
			win.EndDialog(hwnd, win.IDYES)
		case win.IDNO, win.IDCANCEL:
			win.EndDialog(hwnd, win.IDNO)
		case detailsButton:
			notes := win.GetDlgItem(hwnd, notesText)
			summary := win.GetDlgItem(hwnd, summaryText)
			if win.IsWindowVisible(notes) {
				notes, summary = summary, notes
			}
			win.ShowWindow(summary, win.SW_HIDE)
			win.ShowWindow(notes, win.SW_SHOW)
		default:
			return 0
		}
	default:
		return 0
	}
	return 1
}

// Standard DLGTEMPLATE in dialog units. Each DLGITEMTEMPLATE starts on a DWORD boundary.
func prompt(name string, m update.Manifest) (confirmed, shown bool) {
	var data []uint16
	words := func(v ...uint16) { data = append(data, v...) }
	style := func(v uint32) { words(uint16(v), uint16(v>>16), 0, 0) }
	label := func(s string) { data = append(data, windows.StringToUTF16(strings.ReplaceAll(s, "\x00", "�"))...) }
	style(win.WS_POPUP | win.WS_CAPTION | win.WS_SYSMENU | win.DS_CENTER | win.DS_SETFONT | win.DS_MODALFRAME)
	words(6, 0, 0, 294, 145, 0, 0)
	label("SAP MCP 更新")
	words(10)
	label("Microsoft YaHei UI")
	item := func(class, id, x, y, width, height uint16, flags uint32, s string) {
		if len(data)%2 != 0 {
			words(0)
		}
		style(win.WS_CHILD | flags)
		words(x, y, width, height, id, 0xffff, class)
		label(s)
		words(0)
	}
	const button, edit, static = 0x80, 0x81, 0x82
	item(static, 100, 10, 8, 274, 30, win.WS_VISIBLE, fmt.Sprintf("%s · SAP MCP %s → %s", name, sap.Version, m.Version))
	item(static, summaryText, 10, 40, 274, 62, win.WS_VISIBLE, "仅更新当前客户端。升级后请等待任务结束，保存工作并重启该客户端。\r\n\r\n选择稍后提醒或关闭窗口可推迟一天。")
	notes := strings.TrimSpace(m.Notes)
	if notes == "" {
		notes = "此版本未提供更新说明。"
	}
	item(edit, notesText, 10, 40, 274, 62, win.ES_READONLY|win.ES_MULTILINE|win.WS_VSCROLL|win.WS_TABSTOP|win.WS_BORDER, strings.ReplaceAll(strings.ReplaceAll(notes, "\r\n", "\n"), "\n", "\r\n"))
	const visible = win.WS_VISIBLE | win.WS_TABSTOP
	item(button, win.IDYES, 10, 112, 86, 23, visible, "立即升级")
	item(button, win.IDNO, 104, 112, 86, 23, visible|win.BS_DEFPUSHBUTTON, "稍后提醒")
	item(button, detailsButton, 198, 112, 86, 23, visible, "查看详情")
	ret, _, _ := dialogBox.Call(uintptr(win.GetModuleHandle(nil)), uintptr(unsafe.Pointer(&data[0])), 0, dialogProc, 0)
	runtime.KeepAlive(data)
	return ret == win.IDYES, ret == win.IDYES || ret == win.IDNO
}

func notify(body string) {
	title, _ := windows.UTF16PtrFromString("SAP MCP 更新结果")
	msg, _ := windows.UTF16PtrFromString(body)
	windows.MessageBox(0, msg, title, 0x40)
}
