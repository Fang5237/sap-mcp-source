//go:build windows

package sap

import (
	"fmt"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unsafe"

	"github.com/joho/godotenv"
	"golang.org/x/sys/windows"
)

var (
	windowPID      = user32.NewProc("GetWindowThreadProcessId")
	windowText     = user32.NewProc("GetWindowTextW")
	visibleWindow  = user32.NewProc("IsWindowVisible")
	enumWindows    = user32.NewProc("EnumWindows")
	credentialDLL  = windows.NewLazySystemDLL("advapi32.dll")
	readCredential = credentialDLL.NewProc("CredReadW")
	freeCredential = credentialDLL.NewProc("CredFree")
)

func ownerPID(hwnd uintptr) uint32 {
	var pid uint32
	windowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}
func integrity(pid uint32) string {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return "?"
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return "?"
	}
	defer token.Close()
	var size uint32
	// TokenIntegrityLevel starts with a pointer-aligned SID_AND_ATTRIBUTES.
	var buf struct {
		Label windows.SIDAndAttributes
		Extra [512]byte
	}
	// Windows writes a SID pointer back into the same buffer.
	var pin runtime.Pinner
	pin.Pin(&buf)
	defer pin.Unpin()
	if windows.GetTokenInformation(token, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&buf)), uint32(unsafe.Sizeof(buf)), &size) != nil {
		return "?"
	}
	sid := buf.Label.Sid
	if sid == nil || !sid.IsValid() {
		return "?"
	}
	// Use the Windows SID string to avoid retaining pointers to subfields.
	raw, ok := strings.CutPrefix(sid.String(), "S-1-16-")
	rid, err := strconv.ParseUint(raw, 10, 32)
	if !ok || err != nil {
		return "?"
	}
	switch {
	case rid >= 0x4000:
		return "System"
	case rid >= 0x3000:
		return "High"
	case rid >= 0x2000:
		return "Medium"
	case rid >= 0x1000:
		return "Low"
	}
	return "Untrusted"
}

type process struct {
	PID       uint32 `json:"pid"`
	Name      string `json:"name"`
	Title     string `json:"window"`
	Integrity string `json:"integrity"`
}
type windowInventory struct {
	pids   map[uint32]string
	titles map[uint32][]string
}

// Worker requests and EnumWindows callbacks are synchronous on the same STA.
var inspectWindow = windows.NewCallback(func(hwnd uintptr, context uintptr) uintptr {
	pid := ownerPID(hwnd)
	w := activeInventory
	if w != nil && w.pids[pid] != "" {
		if visible, _, _ := visibleWindow.Call(hwnd); visible != 0 {
			var buf [1024]uint16
			windowText.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			w.titles[pid] = append(w.titles[pid], windows.UTF16ToString(buf[:]))
		}
	}
	return 1
})
var activeInventory *windowInventory

func processes() []process {
	out := []process{}
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return out
	}
	defer windows.CloseHandle(h)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	w := windowInventory{map[uint32]string{}, map[uint32][]string{}}
	for e = windows.Process32First(h, &p); e == nil; e = windows.Process32Next(h, &p) {
		name := strings.ToLower(windows.UTF16ToString(p.ExeFile[:]))
		switch name {
		case "saplogon.exe", "sapgui.exe", "saplgpad.exe":
			w.pids[p.ProcessID] = name
		}
	}
	if len(w.pids) == 0 {
		return out
	}
	activeInventory = &w
	enumWindows.Call(inspectWindow, 0)
	activeInventory = nil
	for pid, name := range w.pids {
		level := integrity(pid)
		if len(w.titles[pid]) == 0 {
			w.titles[pid] = []string{""}
		}
		for _, title := range w.titles[pid] {
			out = append(out, process{pid, name, title, level})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// The named object exists exactly while a worker holds its handle. Closing
// the handle (including forced process exit) releases the lease, even on crash.
type lease struct{ h windows.Handle }

func claim(key string) (*lease, error) {
	name, e := windows.UTF16PtrFromString("Local\\SAPGUIStable.v1." + key)
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateMutex(nil, false, name)
	if e != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		if e == windows.ERROR_ALREADY_EXISTS || e == windows.ERROR_ACCESS_DENIED {
			return nil, fail("SESSION_IN_USE", "此窗口已被其他客户端占用。请调用 sap_list_connections 选择其他空闲窗口。")
		}
		return nil, e
	}
	return &lease{h}, nil
}
func (l *lease) close() {
	if l != nil && l.h != 0 {
		windows.CloseHandle(l.h)
		l.h = 0
	}
}
func taken(key string) bool {
	name, e := windows.UTF16PtrFromString("Local\\SAPGUIStable.v1." + key)
	if e != nil {
		return true
	}
	h, e := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if e == nil {
		windows.CloseHandle(h)
		return true
	}
	return e != windows.ERROR_FILE_NOT_FOUND
}

type winCred struct {
	flags, typ         uint32
	target, comment    *uint16
	written            windows.Filetime
	size               uint32
	data               *uint16
	persist, attrCount uint32
	attributes         uintptr
	alias, user        *uint16
}

func storedPassword(target string) (string, error) {
	p, e := windows.UTF16PtrFromString(target)
	if e != nil {
		return "", e
	}
	var c *winCred
	ok, _, e := readCredential.Call(uintptr(unsafe.Pointer(p)), 1, 0, uintptr(unsafe.Pointer(&c)))
	if ok == 0 {
		if e == windows.ERROR_NOT_FOUND {
			return "", nil
		}
		return "", fail("CREDENTIAL_ERROR", "无法读取当前用户的 Windows 普通凭据。")
	}
	defer freeCredential.Call(uintptr(unsafe.Pointer(c)))
	if c.size == 0 {
		return "", nil
	}
	if c.data == nil || c.size%2 != 0 || c.size > 5120 {
		return "", fail("CREDENTIAL_ERROR", "凭据内容格式不正确。")
	}
	data := unsafe.Slice(c.data, int(c.size)/2)
	defer clear(data)
	return strings.TrimRight(string(utf16.Decode(data)), "\x00"), nil
}

type login struct{ client, user, password, lang string }

func credentials(a args) (login, error) {
	var fromFile map[string]string
	if file := os.Getenv("SAP_ENV_FILE"); file != "" {
		var e error
		fromFile, e = godotenv.Read(file)
		if e != nil {
			return login{}, fail("ENV_FILE", "未能读取 SAP_ENV_FILE。请检查路径和格式。")
		}
	}
	read := func(k string) string {
		if s := a.s(k); s != "" {
			return s
		}
		key := "SAP_" + strings.ToUpper(k)
		if s, ok := os.LookupEnv(key); ok {
			return s
		}
		return fromFile[key]
	}
	l := login{client: read("client"), user: read("user"), password: a.s("password"), lang: read("language")}
	if l.password == "" && l.user != "" && l.client != "" {
		target := fmt.Sprintf("SAPGUIStable/%s/%s/%s", a.s("system_description"), l.client, l.user)
		var e error
		l.password, e = storedPassword(target)
		if e != nil {
			return login{}, e
		}
	}
	if l.password == "" {
		l.password = read("password")
	}
	if l.password != "" && l.user == "" {
		return login{}, fail("LOGIN_USER_MISSING", "自动登录需要明确指定用户。")
	}
	return l, nil
}
