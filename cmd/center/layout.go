package main

import (
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

// RcWork and SetBoundsPixels both use physical pixels in this DPI-aware process.
func centerBounds(area walk.Rectangle, dpi int) walk.Rectangle {
	width := min(area.Width, walk.IntFrom96DPI(785, dpi))
	height := min(area.Height, walk.IntFrom96DPI(690, dpi))
	return walk.Rectangle{X: area.X + (area.Width-width)/2, Y: area.Y + (area.Height-height)/2, Width: width, Height: height}
}

func placeCenter(w *walk.MainWindow) {
	var info win.MONITORINFO
	info.CbSize = uint32(unsafe.Sizeof(info))
	if win.GetMonitorInfo(win.MonitorFromWindow(w.Handle(), win.MONITOR_DEFAULTTONEAREST), &info) {
		a := info.RcWork
		area := walk.Rectangle{X: int(a.Left), Y: int(a.Top), Width: int(a.Right - a.Left), Height: int(a.Bottom - a.Top)}
		if area.Width > 0 && area.Height > 0 {
			w.SetBoundsPixels(centerBounds(area, w.DPI()))
		}
	}
}

// Windows can clear focus before reporting the minimized bounds. Remember the
// last focused control while visible, ignoring Walk's fallback during layout.
func followFocus(w *walk.MainWindow, view *walk.ScrollView, status *walk.TextEdit) {
	var minimized, onStatus bool
	watchFocus(view, func(child walk.Widget) {
		if !minimized && !win.IsIconic(w.Handle()) {
			onStatus = child == status
			reveal(view, child)
		}
	})
	w.BoundsChanged().Attach(func() {
		if win.IsIconic(w.Handle()) {
			minimized = true
		} else if minimized {
			minimized = false
			if onStatus {
				w.Synchronize(func() {
					if w.Handle() != 0 && win.GetActiveWindow() == w.Handle() && !win.IsIconic(w.Handle()) {
						status.SetFocus()
						reveal(view, status)
					}
				})
			}
		}
	})
}

func watchFocus(parent walk.Container, focused func(walk.Widget)) {
	children := parent.Children()
	for i := 0; i < children.Len(); i++ {
		child := children.At(i)
		if group, ok := child.(walk.Container); ok {
			watchFocus(group, focused)
		}
		child.FocusedChanged().Attach(func() {
			if child.Focused() {
				focused(child)
			}
		})
	}
}

func reveal(view *walk.ScrollView, child walk.Widget) {
	var origin win.POINT
	var bounds, client win.RECT
	hwnd := view.Handle()
	if !win.ClientToScreen(hwnd, &origin) || !win.GetClientRect(hwnd, &client) || !win.GetWindowRect(child.Handle(), &bounds) {
		return
	}
	// Walk scrolls by twenty logical pixels per line. Align oversized widgets at the start.
	step := max(1, view.IntFrom96DPI(20))
	scroll := func(msg uint32, offset, size, space int) {
		delta := offset + min(size, space) - space
		direction := uintptr(win.SB_LINERIGHT)
		if offset < 0 {
			delta = -offset
			direction = win.SB_LINELEFT
		}
		for ; delta > 0; delta -= step {
			win.SendMessage(hwnd, msg, direction, 0)
		}
	}
	scroll(win.WM_HSCROLL, int(bounds.Left-origin.X), int(bounds.Right-bounds.Left), int(client.Right))
	scroll(win.WM_VSCROLL, int(bounds.Top-origin.Y), int(bounds.Bottom-bounds.Top), int(client.Bottom))
}
