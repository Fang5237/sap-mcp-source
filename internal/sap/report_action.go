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
	return c.reportActionOn(n, a, nil)
}

// Pin each batch check and write to the same page, even between two valid reports.
func (c *controller) reportActionOn(n string, a args, expected Result) Result {
	b := c.binding
	if b == nil {
		return nil
	}
	relative := func(id string) string { return strings.TrimPrefix(id, b.id.id+"/") }
	id := executeReport
	var code string
	filterControl, standardPath := false, true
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
		filterControl, standardPath = true, reportCheck.MatchString(id)
	case "sap_set_field", "verify_filter":
		id = relative(a.s("field_id"))
		filterControl, standardPath = true, reportFilter.MatchString(id)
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
	stop := func() Result { return Failure("SCREEN_CHANGED", "画面发生变化，请停止操作。") }
	interrupted := func() Result {
		v := Failure("QUERY_INTERRUPTED", "查询结果无法确认，请核对画面。")
		v["partial"] = true
		return v
	}
	if expected != nil && !samePage(expected, r) {
		return stop()
	}
	if r["active_window"] != "wnd[0]" {
		return unavailable("page")
	}
	if n == "sap_execute_transaction" && r["transaction"] != code {
		// Before navigation there is no report identity to infer. Validate the landing page once.
		sn := fmt.Sprint(r["screen_number"])
		if r["transaction"] == "SESSION_MANAGER" && r["program"] == "SAPLSMTR_NAVIGATION" && (sn == "100" || sn == "0100") && !strings.HasPrefix(code, "/") && code != "END" && code != "EX" {
			now, err := c.reportScreen(b)
			if err != nil || !samePage(r, now) {
				return stop()
			}
			if do(b.sess, call, "StartTransaction", code) != nil {
				return interrupted()
			}
			after, err := c.reportScreen(b)
			if err != nil || after["active_window"] != "wnd[0]" || statusError(after) {
				return interrupted()
			}
			if fmt.Sprint(after["screen_number"]) == "1000" {
				if after["transaction"] != code || selectionReason(b, after) != "" {
					return interrupted()
				}
				final, err := c.reportScreen(b)
				if err != nil || !samePage(after, final) {
					return interrupted()
				}
			}
			return Success(after)
		}
		return nil
	}
	if fmt.Sprint(r["screen_number"]) != "1000" {
		if filterControl && standardPath {
			return unavailable("page")
		}
		return nil
	}
	if filterControl && !standardPath {
		return unavailable("field_path")
	}
	if reason := selectionReason(b, r); reason != "" {
		return unavailable(reason)
	}
	unchanged := func() bool {
		now, err := c.reportScreen(b)
		if err != nil || !samePage(r, now) || selectionReason(b, now) != "" {
			return false
		}
		after, err := c.reportScreen(b)
		return err == nil && samePage(now, after)
	}
	if n == "sap_execute_transaction" {
		if !unchanged() {
			return stop()
		}
		return Success(r)
	}
	target, err := find(b.sess, id)
	if err != nil {
		if filterControl {
			return unavailable("field_missing")
		}
		return unavailable("execute_button")
	}
	defer target.release()
	verifyTarget := func() string {
		if !filterControl {
			if text(target, "Id") != b.id.id+"/"+id || !reportExecuteButton(target) {
				return "execute_button"
			}
			return ""
		}
		if text(target, "Id") != b.id.id+"/"+id {
			return "field_identity"
		}
		typ := "GuiCTextField"
		if n == "sap_select_checkbox" {
			typ = "GuiCheckBox"
		} else if strings.HasPrefix(id, "wnd[0]/usr/txt") {
			typ = "GuiTextField"
		}
		if text(target, "Type") != typ {
			return "field_type"
		}
		if !editable(target) {
			return "field_readonly"
		}
		return ""
	}
	if reason := verifyTarget(); reason != "" {
		return unavailable(reason)
	}
	if !unchanged() || verifyTarget() != "" || !unchanged() {
		return stop()
	}
	if filterControl {
		if n == "sap_select_checkbox" {
			if do(target, set, "Selected", a.selected) != nil {
				return interrupted()
			}
			v, e := scalar(target, get, "Selected")
			if e != nil || v != a.selected {
				return interrupted()
			}
			after, e := c.reportScreen(b)
			if e != nil || !samePage(r, after) || !unchanged() {
				return interrupted()
			}
			return Success(Result{"selected": a.selected, "matched": true})
		}
		if n == "sap_set_field" && do(target, set, "Text", a.s("value")) != nil {
			return interrupted()
		}
		v, e := scalar(target, get, "Text")
		if e != nil {
			if n == "verify_filter" {
				return unavailable("field_read")
			}
			return interrupted()
		}
		after, e := c.reportScreen(b)
		if e != nil || !samePage(r, after) || !unchanged() {
			return interrupted()
		}
		actual, ok := v.(string)
		if !ok {
			if n == "verify_filter" {
				return unavailable("field_read")
			}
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
	if err != nil || statusError(after) || after["active_window"] != "wnd[0]" {
		return interrupted()
	}
	result := c.pageContext(b, after)
	if result["ok"] != true {
		return interrupted()
	}
	return result
}

func reportExecuteButton(target node) bool {
	label, err := scalar(target, get, "Text")
	return err == nil && editable(target) && label == "" && text(target, "Type") == "GuiButton" && text(target, "IconName") == "B_EXEC" && slices.Contains([]string{"执行(F8)", "Execute(F8)"}, strings.Join(strings.Fields(text(target, "Tooltip")), ""))
}
