package sap

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

const (
	get  = ole.DISPATCH_PROPERTYGET
	call = ole.DISPATCH_METHOD
	set  = ole.DISPATCH_PROPERTYPUT
)

type node interface {
	invoke(int16, string, ...any) (any, error)
	release()
}
type dispatch struct {
	obj *ole.IDispatch
	ids map[string]int32
}

func wrap(d *ole.IDispatch) *dispatch { return &dispatch{d, map[string]int32{}} }
func (d *dispatch) release()          { d.obj.Release() }
func (d *dispatch) invoke(mode int16, name string, params ...any) (any, error) {
	id, ok := d.ids[name]
	if !ok && name != "" {
		ids, e := d.obj.GetIDsOfName([]string{name})
		if e != nil {
			return nil, e
		}
		id = ids[0]
		d.ids[name] = id
	}
	v, e := d.obj.Invoke(id, mode, params...)
	if v != nil {
		defer v.Clear()
	}
	if e != nil {
		return nil, e
	}
	if v == nil {
		return nil, nil
	}
	if p := v.ToIDispatch(); p != nil {
		p.AddRef()
		return wrap(p), nil
	}
	if u := v.ToIUnknown(); u != nil {
		p, e := u.QueryInterface(ole.IID_IDispatch)
		if e != nil {
			return nil, e
		}
		return wrap(p), nil
	}
	value := v.Value()
	switch n := value.(type) {
	case int16:
		return int(n), nil
	case int32:
		return int(n), nil
	case uint16:
		return int(n), nil
	case uint32:
		return int(n), nil
	case uint8:
		return int(n), nil
	}
	return value, nil
}

func hr(e error) uint32 {
	var oe *ole.OleError
	if errors.As(e, &oe) {
		return uint32(oe.Code())
	}
	return 0
}
func disconnected(e error) bool {
	switch hr(e) {
	case 0x80010108, 0x800706BA, 0x800706BE, 0x800706BF, 0x800401FD:
		return true
	}
	return false
}
func transient(e error) bool { return hr(e) == 0x80010001 || hr(e) == 0x8001010A }
func missing(e error) bool   { return hr(e) == 0x80020003 || hr(e) == 0x80020006 || hr(e) == 0x8002000E }
func value(n node, mode int16, name string, args ...any) (any, error) {
	if n == nil {
		return nil, fail("CONTROL_NOT_FOUND", "未找到 SAP 对象，请检查屏幕和控件路径。")
	}
	// Retry only queries rejected by the COM server, never an action.
	for retry := 0; ; retry++ {
		v, e := n.invoke(mode, name, args...)
		if !transient(e) || retry >= 3 || mode == set || mode == call {
			return v, e
		}
		pause((60 * time.Millisecond) << retry)
	}
}
func obj(n node, mode int16, name string, args ...any) (node, error) {
	v, e := value(n, mode, name, args...)
	if e != nil {
		return nil, e
	}
	o, ok := v.(node)
	if !ok || o == nil {
		return nil, fail("CONTROL_NOT_FOUND", "找不到 SAP 控件或集合，请检查当前窗口。")
	}
	return o, nil
}
func scalar(n node, mode int16, name string, args ...any) (any, error) {
	v, e := value(n, mode, name, args...)
	if o, ok := v.(node); ok {
		o.release()
		return nil, fail("UNEXPECTED_TYPE", "SAP 返回了对象，无法作为字段值读取。")
	}
	return v, e
}
func do(n node, mode int16, name string, args ...any) error {
	v, e := value(n, mode, name, args...)
	if o, ok := v.(node); ok {
		o.release()
	}
	return e
}
func text(n node, attr string) string {
	v, _ := scalar(n, get, attr)
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func number(n node, attr string) (int, error) {
	v, e := scalar(n, get, attr)
	if e != nil {
		return 0, e
	}
	i, ok := v.(int)
	if !ok {
		return 0, fail("INVALID_NUMBER", "无法读取 SAP 计数或位置。")
	}
	return i, nil
}
func find(s node, id string) (node, error) { return obj(s, call, "FindById", id) }
func item(n node, i int) (node, error) {
	a, e := obj(n, get|call, "Item", i)
	if missing(e) {
		return obj(n, get|call, "", i)
	}
	return a, e
}
func collection(n node, attr string) (node, int, error) {
	c, e := obj(n, get, attr)
	if e != nil {
		return nil, 0, e
	}
	size, e := number(c, "Count")
	if e != nil {
		c.release()
		return nil, 0, e
	}
	return c, size, nil
}

var (
	ole32           = windows.NewLazySystemDLL("ole32.dll")
	getROT          = ole32.NewProc("GetRunningObjectTable")
	createBC        = ole32.NewProc("CreateBindCtx")
	freeTask        = ole32.NewProc("CoTaskMemFree")
	user32          = windows.NewLazySystemDLL("user32.dll")
	peek            = user32.NewProc("PeekMessageW")
	translate       = user32.NewProc("TranslateMessage")
	dispatchMessage = user32.NewProc("DispatchMessageW")
)

type msg struct {
	HWND           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	X, Y           int32
	Private        uint32
}

func pump() {
	var m msg
	for range 64 {
		p := uintptr(unsafe.Pointer(&m))
		ok, _, _ := peek.Call(p, 0, 0, 0, 1)
		if ok == 0 {
			break
		}
		translate.Call(p)
		dispatchMessage.Call(p)
	}
	runtime.KeepAlive(&m)
}
func pause(d time.Duration) {
	deadline := time.Now().Add(d)
	for left := time.Until(deadline); left > 0; left = time.Until(deadline) {
		pump()
		time.Sleep(min(left, 20*time.Millisecond))
	}
}

// The moniker, enumerator and ROT all inherit IUnknown. Vtable slots below
// follow objidl.h. Interface pointers never leave this STA.
type comInterface struct{ vt *[23]uintptr }

func (u *comInterface) close() { syscall.SyscallN(u.vt[2], uintptr(unsafe.Pointer(u))) }
func fromMoniker(rot, bc, m *comInterface) *ole.IDispatch {
	var name *uint16
	r, _, _ := syscall.SyscallN(m.vt[20], uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(bc)), 0, uintptr(unsafe.Pointer(&name)))
	if r != 0 || name == nil {
		return nil
	}
	defer freeTask.Call(uintptr(unsafe.Pointer(name)))
	if !strings.Contains(strings.ToUpper(windows.UTF16PtrToString(name)), "SAPGUI") {
		return nil
	}
	var unknown *ole.IUnknown
	r, _, _ = syscall.SyscallN(rot.vt[6], uintptr(unsafe.Pointer(rot)), uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(&unknown)))
	if r != 0 || unknown == nil {
		return nil
	}
	defer unknown.Release()
	d, _ := unknown.QueryInterface(ole.IID_IDispatch)
	return d
}
func rotApps(add func(*ole.IDispatch)) {
	var rot, enum, bc *comInterface
	r, _, _ := getROT.Call(0, uintptr(unsafe.Pointer(&rot)))
	if r != 0 || rot == nil {
		return
	}
	defer rot.close()
	r, _, _ = createBC.Call(0, uintptr(unsafe.Pointer(&bc)))
	if r != 0 || bc == nil {
		return
	}
	defer bc.close()
	r, _, _ = syscall.SyscallN(rot.vt[9], uintptr(unsafe.Pointer(rot)), uintptr(unsafe.Pointer(&enum)))
	if r != 0 || enum == nil {
		return
	}
	defer enum.close()
	for {
		var m *comInterface
		var got uint32
		r, _, _ = syscall.SyscallN(enum.vt[3], uintptr(unsafe.Pointer(enum)), 1, uintptr(unsafe.Pointer(&m)), uintptr(unsafe.Pointer(&got)))
		if r != 0 || m == nil || got != 1 {
			break
		}
		d := fromMoniker(rot, bc, m)
		m.close()
		if d != nil {
			add(d)
		}
	}
}
func wrapperApp(add func(*ole.IDispatch)) error {
	u, e := oleutil.CreateObject("SapROTWr.SapROTWrapper")
	if e != nil {
		return e
	}
	defer u.Release()
	d, e := u.QueryInterface(ole.IID_IDispatch)
	if e != nil {
		return e
	}
	defer d.Release()
	root, e := obj(wrap(d), call, "GetROTEntry", "SAPGUI")
	if e != nil {
		return e
	}
	add(root.(*dispatch).obj)
	return nil
}
func applications() ([]node, error) {
	var out []node
	var last error
	seen := map[*ole.IDispatch]bool{}
	accept := func(d *ole.IDispatch) {
		defer d.Release()
		app, e := obj(wrap(d), get|call, "GetScriptingEngine")
		if e != nil {
			last = e
			return
		}
		u, e := app.(*dispatch).obj.QueryInterface(ole.IID_IUnknown)
		if e != nil {
			app.release()
			last = e
			return
		}
		defer u.Release()
		if seen[u] {
			app.release()
			return
		}
		seen[u] = true
		out = append(out, app)
	}
	rotApps(accept)
	if len(out) == 0 {
		e := wrapperApp(accept)
		if last == nil {
			last = e
		}
	}
	if len(out) == 0 {
		if last != nil && hr(last) != 0 {
			return nil, last
		}
		return nil, fail("NO_ENGINE", "未发现 SAP GUI 脚本引擎。请启动 SAP Logon，确认脚本已启用、位数及权限一致。")
	}
	return out, nil
}
func releaseAll(ns []node) {
	for _, n := range ns {
		n.release()
	}
}
