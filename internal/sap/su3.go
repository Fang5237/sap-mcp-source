package sap

import "fmt"

// No caller-supplied transaction, key or control path. Never fall back to
// editing the command field if StartTransaction is unavailable.
func (c *controller) su3Structure() Result {
	original := c.binding
	stage := func(transaction, program, number string) (Result, error) {
		if c.locked() {
			return nil, fail("READ_ONLY", "已切换为只读。")
		}
		if e := c.check(); e != nil {
			return nil, e
		}
		if c.binding != original {
			return nil, fail("SESSION_CHANGED", "会话已变化。")
		}
		s, e := screen(original.sess)
		if e != nil {
			return nil, e
		}
		sn := fmt.Sprint(s["screen_number"])
		if s["transaction"] != transaction || s["program"] != program || (sn != number && !(number == "100" && sn == "0100")) || s["active_window"] != "wnd[0]" || s["title"] == "" {
			return nil, fail("SCREEN_CHANGED", "当前页面不符合查询流程。")
		}
		return s, nil
	}
	menu := func() (Result, error) { return stage("SESSION_MANAGER", "SAPLSMTR_NAVIGATION", "100") }
	page := func() (Result, error) { return stage("SU3", "SAPLSUID_MAINTENANCE", "1100") }
	start, e := menu()
	if e != nil {
		return failure(e)
	}
	if c.locked() {
		return blocked()
	}
	stopped := func() Result {
		r := Failure("QUERY_INTERRUPTED", "请检查 SAP 窗口，勿自动重试。")
		r["partial"] = true
		return r
	}
	// SAP may have switched screens even if COM failed to return a result.
	if e := do(original.sess, call, "StartTransaction", "SU3"); e != nil {
		return stopped()
	}
	before, e := page()
	if e != nil {
		return stopped()
	}
	root, e := obj(original.sess, get, "ActiveWindow")
	if e != nil {
		return stopped()
	}
	id := text(root, "Id")
	if id != "wnd[0]" && id != original.id.id+"/wnd[0]" {
		root.release()
		return stopped()
	}
	result := inspectTree(root, "sap_get_selection_screen", "")
	root.release()
	after, e := page()
	if e != nil || before["title"] != after["title"] || c.locked() {
		return stopped()
	}
	if e := pressKey(original.sess, "wnd[0]", 3); e != nil {
		return stopped()
	}
	end, e := menu()
	if e != nil || end["title"] != start["title"] {
		return stopped()
	}
	delete(result, "next_offset")
	delete(result, "has_more")
	result["transaction"] = end["transaction"]
	return result
}
