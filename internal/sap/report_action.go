package sap

import (
	"fmt"
	"slices"
	"strings"
)

const executeReport = "wnd[0]/tbar[1]/btn[8]"

func (c *controller) reportScreen(b *binding) (Result, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	if b != c.binding || c.locked() {
		return nil, fail("SCREEN_CHANGED", "会话或模式已变化，已停止查询。")
	}
	return screen(b.sess)
}

// nil delegates to the standard validated tool execution. After any effect,
// never fall through to a second execution, even on a COM timeout.
func (c *controller) reportAction(n string, a args) Result {
	b := c.binding
	if b == nil {
		return nil
	}
	relative := func(id string) string { return strings.TrimPrefix(id, b.id.id+"/") }
	id := executeReport
	var code string
	switch n {
	case "sap_execute_transaction":
		code = strings.ToUpper(strings.TrimSpace(a.s("tcode")))
		if strings.HasPrefix(code, "/N") && !strings.Contains(code[2:], "/") {
			code = code[2:]
		}
		if !transactionID.MatchString(code) {
			return nil
		}
	case "sap_select_checkbox":
		id = relative(a.s("checkbox_id"))
		if !reportCheck.MatchString(id) {
			return nil
		}
	case "sap_set_field", "verify_filter":
		id = relative(a.s("field_id"))
		if !reportFilter.MatchString(id) {
			return nil
		}
	case "sap_send_key":
		k, e := keyCode(a.s("key"))
		if e != nil || k != 8 || relative(a.s("window")) != "wnd[0]" {
			return nil
		}
	case "sap_press_button":
		if relative(a.s("button_id")) != executeReport {
			return nil
		}
	default:
		return nil
	}
	r, e := c.reportScreen(b)
	if e != nil {
		return failure(e)
	}
	if code == "" {
		code, _ = r["transaction"].(string)
	}
	rule, ok := activeRule(b, code)
	if !ok {
		return nil
	}
	unchanged := func() bool {
		updated, ok := activeRule(b, code)
		return ok && updated.Program == rule.Program && slices.Equal(updated.Fields, rule.Fields) && !c.locked()
	}
	stop := func() Result {
		return Failure("SCREEN_CHANGED", "未能核实报表 查询画面，已停止。请核对窗口，勿自动重试。")
	}
	interrupted := func() Result {
		v := Failure("QUERY_INTERRUPTED", "查询操作结果不确定，请核对窗口，勿自动重试。")
		v["partial"] = true
		return v
	}
	if n == "sap_execute_transaction" {
		if rule.selection(r) && hasExecute(b) {
			return Success(r)
		} // retain filters if already here
		sn := fmt.Sprint(r["screen_number"])
		if r["active_window"] != "wnd[0]" || r["transaction"] != "SESSION_MANAGER" || r["program"] != "SAPLSMTR_NAVIGATION" || (sn != "100" && sn != "0100") {
			return nil
		}
		now, err := c.reportScreen(b)
		if err != nil || now["active_window"] != r["active_window"] || now["transaction"] != r["transaction"] || now["program"] != r["program"] || now["screen_number"] != r["screen_number"] || now["title"] != r["title"] {
			return stop()
		}
		if !unchanged() {
			return blocked()
		}
		if do(b.sess, call, "StartTransaction", rule.Code) != nil {
			return interrupted()
		}
		after, err := c.reportScreen(b)
		if err != nil || !rule.selection(after) || !hasExecute(b) {
			return interrupted()
		}
		return Success(after)
	}
	if !rule.selection(r) {
		return nil
	}
	filter := n == "sap_set_field" || n == "sap_select_checkbox" || n == "verify_filter"
	if filter && ((rule.Program != "" && !slices.Contains(rule.Fields, id)) || !hasExecute(b)) {
		return nil
	}
	target, err := find(b.sess, id)
	if err != nil {
		return failure(err)
	}
	defer target.release()
	if text(target, "Id") != b.id.id+"/"+id {
		return stop()
	}
	if n == "sap_select_checkbox" {
		if text(target, "Type") != "GuiCheckBox" {
			return stop()
		}
	} else if filter {
		typ := "GuiCTextField"
		if strings.HasPrefix(id, "wnd[0]/usr/txt") {
			typ = "GuiTextField"
		}
		if text(target, "Type") != typ {
			return stop()
		}
	} else {
		// Resolve F8 to this specific Execute button, never send a generic key.
		if !reportExecuteButton(target) {
			return nil
		}
	}
	now, err := c.reportScreen(b)
	if err != nil {
		return failure(err)
	}
	if !rule.selection(now) || now["title"] != r["title"] || now["program"] != r["program"] {
		return stop()
	}
	if !unchanged() {
		return blocked()
	}
	if filter {
		if !hasExecute(b) || text(target, "Id") != b.id.id+"/"+id || !unchanged() {
			return stop()
		}
		if n == "sap_select_checkbox" {
			if do(target, set, "Selected", a.selected) != nil {
				return interrupted()
			}
			v, e := scalar(target, get, "Selected")
			if e != nil || v != a.selected {
				return interrupted()
			}
			after, e := c.reportScreen(b)
			if e != nil || !rule.selection(after) || after["title"] != r["title"] || after["program"] != r["program"] || !unchanged() {
				return interrupted()
			}
			return Success(Result{"selected": a.selected, "matched": true})
		}
		if n == "sap_set_field" && do(target, set, "Text", a.s("value")) != nil {
			return interrupted()
		}
		v, e := scalar(target, get, "Text")
		if e != nil {
			return interrupted()
		}
		after, e := c.reportScreen(b)
		if e != nil || !rule.selection(after) || after["title"] != r["title"] || after["program"] != r["program"] || !unchanged() {
			return interrupted()
		}
		actual, ok := v.(string)
		if !ok {
			return interrupted()
		}
		matched := actual == a.s("value")
		if !matched && n == "sap_set_field" {
			out := Failure("FILTER_MISMATCH", "筛选条件与预期不一致，请在 SAP 核对后再继续。")
			out["matched"], out["empty"], out["partial"], out["failed_field"] = false, actual == "", true, a.s("field_id")
			return out
		}
		return Success(Result{"field_id": a.s("field_id"), "set": n == "sap_set_field", "matched": matched, "empty": actual == ""})
	}
	if !reportExecuteButton(target) || text(target, "Id") != b.id.id+"/"+id || !unchanged() {
		return stop()
	}
	if do(target, call, "Press") != nil {
		return interrupted()
	}
	after, err := c.reportScreen(b)
	if err != nil {
		return interrupted()
	}
	return Success(after)
}

func reportExecuteButton(target node) bool {
	label, err := scalar(target, get, "Text")
	return err == nil && label == "" && text(target, "Type") == "GuiButton" && text(target, "IconName") == "B_EXEC" && slices.Contains([]string{"执行(F8)", "Execute(F8)"}, strings.Join(strings.Fields(text(target, "Tooltip")), ""))
}
