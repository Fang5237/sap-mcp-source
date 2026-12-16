package sap

import (
	"fmt"
	"strings"
	"time"
)

func screen(s node) (Result, error) {
	if e := ready(s, 12*time.Second); e != nil {
		return nil, e
	}
	i, e := obj(s, get, "Info")
	if e != nil {
		return nil, e
	}
	defer i.release()
	w, e := obj(s, get, "ActiveWindow")
	if e != nil {
		return nil, e
	}
	defer w.release()
	win := text(w, "Id")
	if p := strings.LastIndex(win, "wnd["); p >= 0 {
		win = win[p:]
	} else {
		return nil, fail("NO_WINDOW", "无法确认活动窗口。")
	}
	sn, e := scalar(i, get, "ScreenNumber")
	if e != nil {
		return nil, e
	}
	r := Result{"active_window": win, "title": text(w, "Text"), "program": text(i, "Program"), "screen_number": sn, "transaction": text(i, "Transaction"), "message": nil, "message_type": "", "message_id": "", "message_number": ""}
	for _, id := range []string{win, "wnd[0]"} {
		bar, e := find(s, id+"/sbar")
		if e != nil {
			if disconnected(e) {
				return nil, e
			}
			continue
		}
		r["message"] = text(bar, "Text")
		r["message_type"] = text(bar, "MessageType")
		r["message_id"] = text(bar, "MessageId")
		r["message_number"] = text(bar, "MessageNumber")
		bar.release()
		break
	}
	return r, nil
}
func setField(s node, id, val string) error {
	f, e := find(s, id)
	if e != nil {
		return e
	}
	defer f.release()
	return do(f, set, "Text", val)
}
func readField(s node, id string) (Result, error) {
	f, e := find(s, id)
	if e != nil {
		return nil, e
	}
	defer f.release()
	typ, e := scalar(f, get, "Type")
	if e != nil {
		return nil, e
	}
	if strings.Contains(strings.ToLower(fmt.Sprint(typ)), "password") || strings.Contains(strings.ToLower(id), "/pwd") {
		return nil, fail("SENSITIVE_FIELD", "不能读取密码字段。")
	}
	v, e := scalar(f, get, "Text")
	if e != nil {
		return nil, e
	}
	return Result{"field_id": id, "value": v}, nil
}
func pressKey(s node, window string, k int) error {
	w, e := find(s, window)
	if e != nil {
		return e
	}
	defer w.release()
	return do(w, call, "SendVKey", k)
}
func sessionIDs(conn node) (map[string]int, error) {
	col, size, e := children(conn, "Sessions")
	if e != nil {
		return nil, e
	}
	defer col.release()
	ids := map[string]int{}
	for n := 0; n < size; n++ {
		s, e := item(col, n)
		if e != nil {
			return nil, e
		}
		id := text(s, "Id")
		s.release()
		if id == "" {
			return nil, fail("UNCONFIRMED_ID", "无法确认窗口列表。")
		}
		ids[id] = n
	}
	return ids, nil
}
func (c *controller) transaction(raw string) (Result, error) {
	b := c.binding
	cmd := strings.TrimSpace(raw)
	up := strings.ToUpper(cmd)
	if !strings.HasPrefix(cmd, "/") || strings.HasPrefix(up, "/N") && len(cmd) > 2 && !strings.EqualFold(cmd, "/nend") && !strings.EqualFold(cmd, "/nex") {
		if strings.HasPrefix(up, "/N") {
			cmd = cmd[2:]
		}
		e := do(b.sess, call, "StartTransaction", cmd)
		if !missing(e) {
			if e != nil {
				return nil, e
			}
			return screen(b.sess)
		}
		cmd = "/n" + cmd
	}
	newWindow := strings.HasPrefix(up, "/O") && len(cmd) > 2
	var before map[string]int
	var e error
	if newWindow {
		before, e = sessionIDs(b.conn)
		if e != nil {
			return nil, e
		}
	}
	if e = setField(b.sess, "wnd[0]/tbar[0]/okcd", cmd); e != nil {
		return nil, e
	}
	if e = pressKey(b.sess, "wnd[0]", 0); e != nil {
		return nil, e
	}
	if newWindow {
		until := time.Now().Add(8 * time.Second)
		for time.Now().Before(until) {
			after, e := sessionIDs(b.conn)
			if e != nil {
				return nil, e
			}
			ids := []string{}
			for id := range after {
				if _, ok := before[id]; !ok {
					ids = append(ids, id)
				}
			}
			if len(ids) > 1 {
				break
			}
			if len(ids) == 1 {
				s, e := at(b.conn, "Sessions", after[ids[0]])
				if e != nil {
					return nil, e
				}
				defer s.release()
				if e = ready(s, 8*time.Second); e != nil {
					return nil, e
				}
				id, e := c.identify(s)
				if e != nil {
					return nil, e
				}
				if id.id != ids[0] || id.user != b.id.user || id.client != b.id.client || id.system != b.id.system {
					break
				}
				if !strings.EqualFold(textFromInfo(s, "Transaction"), strings.TrimSpace(cmd[2:])) {
					pause(150 * time.Millisecond)
					continue
				}
				if _, e = c.bind(b.app, b.conn, s, true); e != nil {
					return nil, e
				}
				return screen(s)
			}
			pause(100 * time.Millisecond)
		}
		return nil, fail("NEW_SESSION_UNCERTAIN", "命令已发出，未能唯一确认目标窗口。请列出会话后手动选择，不要重复执行。")
	}
	return screen(b.sess)
}
func textFromInfo(s node, key string) string {
	i, e := obj(s, get, "Info")
	if e != nil {
		return ""
	}
	defer i.release()
	return text(i, key)
}
func (c *controller) run(name string, a args) (Result, error) {
	switch name {
	case "sap_health_check":
		return c.diagnose(), nil
	case "sap_list_instances":
		return Result{"instances": processes(), "current_elevated": elevated()}, nil
	case "sap_list_connections":
		rows, _, e := c.connections()
		return Result{"connections": rows}, e
	case "sap_connect_existing":
		return c.existing(a)
	case "sap_connect":
		return c.connect(a)
	case "sap_disconnect":
		return c.disconnect()
	}
	if e := c.check(); e != nil {
		return nil, e
	}
	s := c.binding.sess
	switch name {
	case "sap_get_session_info":
		return info(s)
	case "sap_get_screen_info":
		return screen(s)
	case "sap_execute_transaction":
		return c.transaction(a.s("tcode"))
	case "sap_send_key":
		k, e := keyCode(a.s("key"))
		if e != nil {
			return nil, e
		}
		if e = pressKey(s, a.s("window"), k); e != nil {
			return nil, e
		}
		return screen(s)
	case "sap_read_field":
		return readField(s, a.s("field_id"))
	case "sap_set_field":
		id := a.s("field_id")
		if e := setField(s, id, a.s("value")); e != nil {
			return nil, e
		}
		return Result{"field_id": id, "set": true}, nil
	case "sap_set_batch_fields":
		done := Result{}
		for _, f := range a.fields {
			if e := setField(s, f.id, f.value); e != nil {
				return Result{"set": done, "failed_field": f.id, "partial": len(done) > 0}, e
			}
			done[f.id] = Result{"field_id": f.id, "set": true}
		}
		return Result{"set": done}, nil
	case "sap_press_button":
		if a.button == nil {
			return nil, fail("BUTTON_UNVERIFIED", "缺少本次按钮快照，已停止点击。")
		}
		btn, e := find(s, a.s("button_id"))
		if e != nil {
			return nil, e
		}
		defer btn.release()
		if current, err := inspectButton(btn); err != nil || current != *a.button {
			return nil, fail("SCREEN_CHANGED", "按钮已变化或无法核实，已停止点击。请重新核对 SAP 画面。")
		}
		if c.locked() {
			return nil, fail("READ_ONLY", "已切换到只读模式，未点击按钮。")
		}
		if e = do(btn, call, "Press"); e != nil {
			return nil, e
		}
		return screen(s)
	case "sap_select_checkbox":
		id := a.s("checkbox_id")
		cb, e := find(s, id)
		if e != nil {
			return nil, e
		}
		defer cb.release()
		if e = do(cb, set, "Selected", a.selected); e != nil {
			return nil, e
		}
		return Result{"checkbox_id": id, "selected": a.selected}, nil
	case "sap_read_table":
		return readTable(s, a)
	}
	return nil, invalid("工具不存在。")
}
func (c *controller) execute(req Request) Result {
	a, e := parse(req)
	if e != nil {
		return failure(e)
	}
	return c.executeParsed(req.Name, a)
}
func (c *controller) executeParsed(name string, a args) Result {
	out, e := c.run(name, a)
	if e != nil {
		if disconnected(e) {
			c.drop()
		}
		r := failure(e)
		for k, v := range out {
			r[k] = v
		}
		return r
	}
	if _, ok := out["ok"]; ok {
		return out
	}
	return Success(out)
}
