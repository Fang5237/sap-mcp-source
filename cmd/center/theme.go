package main

import (
	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"syscall"
	"unsafe"
)

// Keep the native push button for focus, keyboard, accessibility and hit testing.
var (
	common     = windows.NewLazySystemDLL("comctl32.dll")
	subclass   = common.NewProc("SetWindowSubclass")
	nextProc   = common.NewProc("DefSubclassProc")
	graphics   = windows.NewLazySystemDLL("gdi32.dll")
	brushColor = graphics.NewProc("SetDCBrushColor")
	penColor   = graphics.NewProc("SetDCPenColor")

	buttonProc = syscall.NewCallback(drawControl)
	buttons    = map[win.HWND]*walk.PushButton{}
)

func styleButtons(group walk.Container) {
	children := group.Children()
	for i := 0; i < children.Len(); i++ {
		child := children.At(i)
		if nested, ok := child.(walk.Container); ok {
			styleButtons(nested)
		}
		if b, ok := child.(*walk.PushButton); ok {
			h := b.Handle()
			buttons[h] = b
			b.Disposing().Attach(func() { delete(buttons, h) })
			subclass.Call(uintptr(win.GetParent(h)), buttonProc, 1, 0)
		}
	}
}
func highContrast() bool {
	var hc win.HIGHCONTRAST
	hc.CbSize = uint32(unsafe.Sizeof(hc))
	return !win.SystemParametersInfo(win.SPI_GETHIGHCONTRAST, hc.CbSize, unsafe.Pointer(&hc), 0) || hc.DwFlags&win.HCF_HIGHCONTRASTON != 0
}

func drawControl(hwnd win.HWND, msg uint32, w, l, id, data uintptr) uintptr {
	if msg == win.WM_NOTIFY && l != 0 {
		// LPARAM is an integer for messages such as WM_PRINTCLIENT. Only
		// WM_NOTIFY borrows a native pointer for the duration of this callback.
		d := *(**win.NMCUSTOMDRAW)(unsafe.Pointer(&l))
		if b := buttons[d.Hdr.HwndFrom]; b != nil && d.Hdr.Code == ^uint32(11) && d.DwDrawStage == win.CDDS_PREPAINT && !highContrast() {
			paintAction(b, d)
			return win.CDRF_SKIPDEFAULT
		}
	}
	result, _, _ := nextProc.Call(uintptr(hwnd), uintptr(msg), w, l)
	return result
}
func paintAction(b *walk.PushButton, d *win.NMCUSTOMDRAW) {
	rgb := walk.RGB
	title := b.Text()
	hot := d.UItemState&win.CDIS_HOT != 0
	down := d.UItemState&win.CDIS_SELECTED != 0
	bg, line, fg := rgb(255, 255, 255), rgb(198, 211, 227), rgb(36, 61, 92)
	if hot || down {
		bg, line = rgb(234, 243, 255), rgb(111, 153, 210)
	}
	if down {
		bg = rgb(214, 230, 250)
	}
	switch title {
	case "安装 / 修复":
		bg = rgb(225, 239, 255)
		if hot {
			bg = rgb(210, 231, 255)
		}
		if down {
			bg = rgb(195, 220, 250)
		}
		line, fg = rgb(181, 211, 247), rgb(21, 83, 159)
	case "最近导出", "操作记录", "离线手册", "诊断包":
		if !hot && !down {
			line = bg
			fg = rgb(62, 86, 114)
		}
	case "删除", "卸载":
		if !hot && !down {
			line = bg
		}
		fg = rgb(165, 48, 52)
		if hot || down {
			bg, line = rgb(255, 240, 240), rgb(215, 131, 131)
		}
	case "手动添加", "本机自检", "检查 SAP", "启用":
		fg = rgb(19, 76, 153)
		if !hot && !down {
			bg = rgb(239, 245, 255)
			line = rgb(190, 211, 242)
		}
	}
	if !b.Enabled() || d.UItemState&win.CDIS_DISABLED != 0 {
		bg, line, fg = rgb(243, 245, 248), rgb(224, 228, 234), rgb(120, 132, 149)
	}
	dc := d.Hdc
	save := win.SaveDC(dc)
	defer win.RestoreDC(dc, save)
	win.SelectObject(dc, win.GetStockObject(win.DC_BRUSH))
	win.SelectObject(dc, win.GetStockObject(win.DC_PEN))
	if title != "取消检测" {
		brushColor.Call(uintptr(dc), 0xffffff)
		penColor.Call(uintptr(dc), 0xffffff)
		win.RoundRect(dc, d.Rc.Left, d.Rc.Top, d.Rc.Right, d.Rc.Bottom, 1, 1)
	}
	brushColor.Call(uintptr(dc), uintptr(bg))
	penColor.Call(uintptr(dc), uintptr(line))
	r := d.Rc
	radius := int32(b.IntFrom96DPI(9))
	win.RoundRect(dc, r.Left, r.Top, r.Right, r.Bottom, radius, radius)
	win.SelectObject(dc, win.HGDIOBJ(win.SendMessage(b.Handle(), win.WM_GETFONT, 0, 0)))
	win.SetTextColor(dc, win.COLORREF(fg))
	win.SetBkMode(dc, win.TRANSPARENT)
	text, _ := syscall.UTF16PtrFromString(title)
	win.DrawTextEx(dc, text, -1, &r, win.DT_CENTER|win.DT_VCENTER|win.DT_SINGLELINE|win.DT_NOPREFIX, nil)
	if b.Focused() {
		r.Left += 3
		r.Top += 3
		r.Bottom -= 3
		r.Right -= 3
		win.DrawFocusRect(dc, &r)
	}
}
