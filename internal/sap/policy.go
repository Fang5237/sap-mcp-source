package sap

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

func Home() string { return filepath.Join(os.Getenv("LOCALAPPDATA"), "SAPGUIStable") }
func ReadOnly() bool {
	if !filepath.IsAbs(Home()) {
		return true
	}
	_, err := os.Stat(filepath.Join(Home(), "readonly"))
	return !os.IsNotExist(err)
}
func Allowed(name string, ro bool) bool {
	if !ro {
		return true
	}
	switch name {
	case "sap_health_check", "sap_list_instances", "sap_list_connections", "sap_connect_existing", "sap_disconnect", "sap_get_session_info", "sap_get_screen_info", "sap_read_field", "sap_read_table", "sap_get_screen_tree", "sap_find_control", "sap_get_status_bar", "sap_get_popup", "sap_list_tables", "sap_get_selection_screen", "sap_wait_ready", "sap_get_table_summary", "sap_export_excel", "sap_get_export_status", "sap_cancel_export", "sap_list_query_templates":
		return true
	}
	return false
}
func (c *controller) locked() bool {
	if c.readonly != nil {
		return c.readonly()
	}
	return ReadOnly()
}

var timedBox = user32.NewProc("MessageBoxTimeoutW")

func confirmLocal(body string) bool {
	if timedBox.Find() != nil || len([]rune(body)) > 950 {
		return false
	}
	msg, e := windows.UTF16PtrFromString(body)
	if e != nil {
		return false
	}
	title, _ := windows.UTF16PtrFromString("SAP 智能助手  ·  仅允许本次请求？")
	v, _, _ := timedBox.Call(0, uintptr(unsafe.Pointer(msg)), uintptr(unsafe.Pointer(title)), 0x4|0x100|0x30|0x10000, 0, 40000)
	return v == 6
}
func (c *controller) ask(body string) bool {
	fn := c.confirm
	if fn == nil {
		fn = confirmLocal
	}
	start := time.Now()
	return fn(body+"\n\n请求方为当前 AI 客户端（身份未核实）。不确定请选否。40 秒后自动取消。") && time.Since(start) < 40*time.Second
}
func denied() Result {
	return Failure("CONSENT_DENIED", "未获本次本机确认，已停止。请勿自动重试。")
}
func blocked() Result { return Failure("READ_ONLY", "当前为只读模式，已阻止操作。") }
func (c *controller) fingerprint() (string, error) {
	if e := c.check(); e != nil {
		return "", e
	}
	b := c.binding
	r, e := screen(b.sess)
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("系统 %q  客户端 %q  会话 %q  窗口 %q\n事务 %q  程序 %q  屏幕 %v  %v\n标题 %q", b.id.system, b.id.client, b.id.id, b.id.window, r["transaction"], r["program"], r["screen_number"], r["active_window"], r["title"]), nil
}
func (c *controller) authorize(name, body string) Result {
	if !Allowed(name, c.locked()) {
		return blocked()
	}
	var before string
	var e error
	if name != "sap_connect" {
		before, e = c.fingerprint()
		if e != nil {
			return failure(e)
		}
	}
	if !c.ask(before + "\n\n" + body) {
		return denied()
	}
	if !Allowed(name, c.locked()) {
		return blocked()
	}
	if name != "sap_connect" {
		after, e := c.fingerprint()
		if e != nil {
			return failure(e)
		}
		if before != after {
			return Failure("SCREEN_CHANGED", "画面已变化，确认失效。")
		}
	}
	return nil
}
func localValue(id, v string) string {
	for _, k := range []string{"pass", "pwd", "secret", "token", "bank", "iban", "account", "passwd", "密码", "账号", "证件"} {
		if strings.Contains(strings.ToLower(id), k) {
			return "[已遮蔽]"
		}
	}
	if len([]rune(v)) > 128 {
		return "[长内容已遮蔽]"
	}
	return fmt.Sprintf("%q", v)
}
func actionText(n string, a args) string {
	switch n {
	case "sap_connect":
		return fmt.Sprintf("新建 SAP 连接并尝试登录 %q，客户端 %q，用户 %q（空白项使用本机设置）", a.s("system_description"), a.s("client"), a.s("user"))
	case "sap_disconnect":
		return "关闭助手创建的 SAP 会话，未保存内容可能丢失。"
	case "sap_execute_transaction":
		return fmt.Sprintf("切换事务 %q，当前编辑可能丢失。", a.s("tcode"))
	case "sap_set_field":
		return fmt.Sprintf("填写字段 %q 为 %s", a.s("field_id"), localValue(a.s("field_id"), a.s("value")))
	case "sap_select_checkbox":
		return fmt.Sprintf("更改复选框 %q，选中 = %t", a.s("checkbox_id"), a.selected)
	case "sap_press_button":
		return fmt.Sprintf("点击按钮 %q，可能保存、提交或过账，请核对 SAP 画面。", a.s("button_id"))
	case "sap_send_key":
		return fmt.Sprintf("向 %q 发送按键 %q，可能保存、提交或过账。", a.s("window"), a.s("key"))
	}
	return ""
}
func redact(r Result) Result {
	for _, k := range []string{"user", "description", "title", "message", "window", "password"} {
		delete(r, k)
	}
	for _, v := range r {
		switch x := v.(type) {
		case []Result:
			for _, row := range x {
				redact(row)
			}
		case []process:
			for i := range x {
				x[i].Title = ""
			}
		}
	}
	return r
}
func (c *controller) secure(req Request) Result {
	n := req.Name
	a, e := parse(req)
	if e != nil {
		return failure(e)
	}
	if !Allowed(n, c.locked()) {
		return blocked()
	}
	switch n {
	case "sap_disconnect":
		if c.binding == nil || !c.binding.owned {
			return c.execute(req)
		}
		if c.locked() {
			c.drop()
			return Success(Result{"closed": false, "disconnected": true})
		}
	case "sap_set_batch_fields":
		done := Result{}
		for _, f := range a.fields {
			b := args{strings: map[string]string{"field_id": f.id, "value": f.value}}
			err := c.authorize(n, actionText("sap_set_field", b))
			if err == nil {
				if _, e := c.run("sap_set_field", b); e != nil {
					err = failure(e)
				}
			}
			if err != nil {
				err["partial"] = len(done) > 0
				err["set"] = done
				err["failed_field"] = f.id
				return err
			}
			done[f.id] = Result{"set": true}
		}
		return Success(Result{"set": done})
	case "sap_read_field", "sap_read_table":
		if !a.details || a.columnsOnly {
			if err := c.check(); err != nil {
				return failure(err)
			}
			if n == "sap_read_field" {
				f, err := find(c.binding.sess, a.s("field_id"))
				if err != nil {
					return failure(err)
				}
				defer f.release()
				return Success(Result{"field_id": a.s("field_id"), "type": text(f, "Type"), "details_withheld": true})
			}
			a.columnsOnly = true
			r, err := readTable(c.binding.sess, a)
			if err != nil {
				return failure(err)
			}
			r["details_withheld"] = true
			return Success(r)
		}
		body := fmt.Sprintf("把字段 %q 的值发送给 AI。", a.s("field_id"))
		if n == "sap_read_table" {
			if len(a.columns) == 0 || a.i("max_rows") < 1 || a.i("max_rows") > 1000 {
				return Failure("SELECT_RANGE", "请指定列和 1 至 1000 行明细。")
			}
			body = fmt.Sprintf("将表 %q 第 %d 行起最多 %d 行，共 %d 列的明细发送给 AI。列 %q（行号从 0 起）", a.s("table_id"), a.i("start_row"), a.i("max_rows"), len(a.columns), a.columns)
		}
		if d := c.authorize(n, body); d != nil {
			return d
		}
		return c.execute(req)
	}
	if body := actionText(n, a); body != "" {
		if d := c.authorize(n, body); d != nil {
			return d
		}
	}
	return redact(c.execute(req))
}
func VisibleTools() []Spec {
	ro := ReadOnly()
	out := []Spec{}
	for _, s := range Tools() {
		if Allowed(s.Name, ro) {
			out = append(out, s)
		}
	}
	return out
}
func Tools() []Spec {
	specs := legacyTools()
	for i := range specs {
		s := &specs[i]
		if s.Name == "sap_read_table" || s.Name == "sap_read_field" {
			s.Schema["properties"].(Result)["include_details"] = property("boolean", "仅在用户要求发送选定明细给 AI 时申请一次本机确认", false)
			s.Description += " 默认仅返回结构。明细须 include_details=true 并由本人确认，读表需明确选列。"
		}
	}
	return specs
}
