package sap

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

type controller struct {
	channel            string
	auditSession       string
	reason             string
	revision           uint64
	completed          map[[32]byte]*exportJob
	approved, rejected int
	job                *exportJob
	binding            *binding
	confirm            func(string) bool
	readonly           func() bool
	apps               func() ([]node, error)
	identify           func(node) (identity, error)
	lookup             func(args) (login, error)
}

func newController() *controller {
	return &controller{apps: applications, identify: identify, lookup: credentials}
}

type identity struct{ window, id, system, client, user, session string }
type binding struct {
	app, conn, sess node
	id              identity
	owned           bool
	lock            *lease
}

func (b *binding) close() {
	if b == nil {
		return
	}
	b.sess.release()
	b.conn.release()
	b.app.release()
	b.lock.close()
}
func (c *controller) drop() { c.binding.close(); c.binding = nil }

func identify(s node) (identity, error) {
	win, e := find(s, "wnd[0]")
	if e != nil {
		return identity{}, e
	}
	defer win.release()
	hwnd, e := number(win, "Handle")
	if e != nil {
		return identity{}, e
	}
	pid := ownerPID(uintptr(uint32(hwnd)))
	if pid == 0 || hwnd == 0 {
		return identity{}, fail("NO_WINDOW", "无法确定主窗口身份，未绑定。")
	}
	info, e := obj(s, get, "Info")
	if e != nil {
		return identity{}, e
	}
	defer info.release()
	id := identity{fmt.Sprintf("%d.%d", pid, uint32(hwnd)), text(s, "Id"), text(info, "SystemName"), text(info, "Client"), text(info, "User"), text(info, "SystemSessionId")}
	if id.id == "" {
		return identity{}, fail("NO_SESSION_ID", "无法确认 SAP 会话 ID。")
	}
	return id, nil
}
func ready(s node, wait time.Duration) error {
	until := time.Now().Add(wait)
	for {
		busy, e := scalar(s, get, "Busy")
		if e != nil {
			return e
		}
		if busy == false {
			return nil
		}
		if time.Now().After(until) {
			return fail("SAP_BUSY", "SAP 窗口仍在忙碌，请稍后检查屏幕。")
		}
		pause(80 * time.Millisecond)
	}
}
func info(s node) (Result, error) {
	i, e := obj(s, get, "Info")
	if e != nil {
		return nil, e
	}
	defer i.release()
	r := Result{}
	for _, f := range [][2]string{{"SystemName", "system"}, {"SystemNumber", "system_number"}, {"Client", "client"}, {"User", "user"}, {"Language", "language"}, {"Transaction", "transaction"}, {"Program", "program"}, {"ScreenNumber", "screen_number"}, {"SessionNumber", "session_number"}} {
		v, e := scalar(i, get, f[0])
		if e != nil {
			return nil, e
		}
		if f[0] == "SystemNumber" {
			v = fmt.Sprint(v)
		}
		r[f[1]] = v
	}
	return r, nil
}

func children(n node, prop string) (node, int, error) {
	col, count, e := collection(n, prop)
	if missing(e) {
		return collection(n, "Children")
	}
	return col, count, e
}
func at(parent node, name string, index int) (node, error) {
	list, size, e := children(parent, name)
	if e != nil {
		return nil, e
	}
	defer list.release()
	if index < 0 || index >= size {
		return nil, fail("INDEX_OUT_OF_RANGE", "连接或会话序号超出范围。请重新调用 sap_list_connections。")
	}
	return item(list, index)
}
func (c *controller) describe(s node, index int) Result {
	row := Result{"index": index}
	if ready(s, 0) != nil {
		row["error"] = "会话忙碌或暂时不可访问"
		return row
	}
	id, e := c.identify(s)
	if e != nil {
		row["error"] = "无法识别会话"
		return row
	}
	row["id"] = id.id
	row["user"] = id.user
	row["system"] = id.system
	row["client"] = id.client
	row["logged_in"] = strings.TrimSpace(id.user) != ""
	i, e := obj(s, get, "Info")
	if e == nil {
		row["transaction"] = text(i, "Transaction")
		i.release()
	}
	current := c.binding != nil && id == c.binding.id
	row["current"] = current
	row["in_use"] = taken(id.window)
	row["available"] = current || row["in_use"] == false
	return row
}
func (c *controller) connections() ([]Result, int, error) {
	rows := []Result{}
	apps, e := c.apps()
	if e != nil {
		return rows, 0, e
	}
	defer releaseAll(apps)
	for ei, a := range apps {
		list, count, e := children(a, "Connections")
		if e != nil {
			return rows, len(apps), e
		}
		for ci := 0; ci < count; ci++ {
			row := Result{"engine_index": ei, "connection_index": ci, "session_count": 0, "sessions": []Result{}}
			rows = append(rows, row)
			conn, err := item(list, ci)
			if err != nil {
				row["error"] = "无法读取连接"
				continue
			}
			desc := text(conn, "Description")
			if desc == "" {
				desc = fmt.Sprintf("连接 %d", ci)
			}
			row["description"] = desc
			sessions, size, err := children(conn, "Sessions")
			if err != nil {
				row["error"] = "会话不可用，请检查服务端 SAP GUI Scripting 设置。"
			} else {
				ss := []Result{}
				for si := 0; si < size; si++ {
					s, err := item(sessions, si)
					if err != nil {
						ss = append(ss, Result{"index": si, "error": "读取失败"})
						continue
					}
					ss = append(ss, c.describe(s, si))
					s.release()
				}
				row["session_count"] = size
				row["sessions"] = ss
				sessions.release()
			}
			conn.release()
		}
		list.release()
	}
	return rows, len(apps), nil
}
func (c *controller) diagnose() Result {
	checks := []Result{}
	passed := true
	add := func(item string, ok bool, detail string) {
		checks = append(checks, Result{"item": item, "ok": ok, "detail": detail})
		passed = passed && ok
	}
	add("COM 线程", true, "Windows/"+runtime.GOARCH+"，STA 已初始化")
	procs := processes()
	if len(procs) == 0 {
		add("SAP GUI 进程", false, "未发现 SAP GUI，请启动 SAP Logon 并登录。")
	} else {
		add("SAP GUI 进程", true, fmt.Sprintf("检测到 %d 条窗口或进程记录", len(procs)))
	}
	level := integrity(uint32(os.Getpid()))
	compatible, known := false, false
	for _, p := range procs {
		if p.Integrity != "?" && level != "?" {
			known = true
			compatible = compatible || p.Integrity == level
		}
	}
	if known && !compatible {
		add("UAC 权限", false, "SAP 和 MCP 的完整性级别不同，请尽量使用同一个普通用户运行。")
	} else {
		detail := "当前进程 " + level
		if !known {
			detail += "，无法比较 SAP 权限"
		}
		add("UAC 权限", compatible, detail)
	}
	conns, count, e := c.connections()
	detail := fmt.Sprintf("%d 个引擎，%d 个连接", count, len(conns))
	if e != nil {
		detail = "请检查 SAP 脚本支持和进程位数"
	}
	add("SAP GUI Scripting", count > 0 && e == nil, detail)
	total, logged := 0, 0
	for _, conn := range conns {
		for _, s := range conn["sessions"].([]Result) {
			total++
			if s["logged_in"] == true {
				logged++
			}
		}
	}
	add("登录状态", logged > 0, fmt.Sprintf("%d 个会话，其中 %d 个已确认登录。", total, logged))
	summary := "检查通过，可使用 sap_list_connections 选择窗口。"
	if !passed {
		summary = "部分检查未通过，请查看 checks 中的 detail。"
	}
	return Result{"ok": passed, "summary": summary, "checks": checks, "sap_processes": procs}
}
func failure(e error) Result {
	var f *fault
	if errors.As(e, &f) {
		return Failure(f.code, f.message)
	}
	if disconnected(e) {
		return Failure("SESSION_LOST", "SAP 会话已断开，请重新检查连接。未自动重放操作。")
	}
	if transient(e) {
		return Failure("SAP_BUSY", "SAP 拒绝了本次调用，请检查弹窗和忙碌状态。")
	}
	if h := hr(e); h != 0 {
		msg := "SAP COM 调用失败，请检查当前屏幕、控件路径和权限。"
		switch h {
		case 0x80040154:
			msg = "SAP ROT 组件未注册，请检查 SAP 安装和程序位数。"
		case 0x80070005:
			msg = "SAP 访问被拒绝，请检查 UAC 权限和脚本设置。"
		case 0x8001010F:
			msg = "当前线程未初始化 COM。"
		}
		r := Failure("COM_ERROR", msg)
		r["hresult"] = fmt.Sprintf("0x%08X", h)
		return r
	}
	return Failure("SAP_ERROR", "SAP 操作失败，请检查会话状态。")
}
