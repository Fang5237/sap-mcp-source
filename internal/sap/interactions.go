package sap

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func interactions() []Spec {
	id := str("当前窗口控件的完整技术路径，含 wnd[n]")
	col := str("ALV 技术列名")
	row := property("integer", "从零开始的行号")
	list := func(desc string) Result {
		return Result{"type": "array", "items": str(desc), "minItems": 1, "maxItems": 100, "uniqueItems": true}
	}
	action := func(name, desc string, props Result, required ...string) Spec {
		if props == nil {
			props = Result{}
		}
		props["control_id"] = id
		return tool(name, desc+"。核验失败后停止，勿重试。", false, true, props, append([]string{"control_id"}, required...)...)
	}
	return []Spec{
		tool("inspect_context", "一次获取会话、画面、状态、弹窗、筛选页识别和控件结构，不含明细。后续分页用 sap_get_screen_tree。", true, false, nil),
		tool("wait_for_screen", "等待指定事务、窗口和屏幕号。不按键。默认等待 5 秒，上限 20 秒。", true, false, Result{"transaction": str("事务码"), "screen_number": property("integer", "屏幕号，例如 1000"), "window": str("例如 wnd[0]"), "wait_seconds": Result{"type": "integer", "minimum": 0, "maximum": 20, "default": 5, "description": "等待秒数"}}, "transaction", "screen_number", "window"),
		action("set_multi_selection", "在已打开的多选弹窗 GuiTableControl 中填写可见空白单值行并逐行回读，保留其余行，不自动确认。control_id 为表路径", Result{"values": list("单值"), "column_index": property("integer", "从零开始的单值列序号")}, "values", "column_index"),
		action("select_dropdown", "按技术键选择下拉项", Result{"option_key": str("选项键")}, "option_key"),
		action("select_radio", "选中单选项", nil), action("select_tab", "切换页签", nil),
		action("handle_dialog", "按精确标题及按钮文字处理当前模态框。可能提交数据，建议询问", Result{"title": str("精确窗口标题"), "label": str("精确按钮文字")}, "title", "label"),
		action("select_table_rows", "选择 ALV 行", Result{"rows": list("从零开始的行号字符串，严格递增")}, "rows"),
		action("open_table_cell", "双击 ALV 单元格，要求出现指定目标画面", Result{"row": row, "column": col, "target_window": str("目标 wnd[n]"), "target_program": str("目标程序"), "target_screen": property("integer", "目标屏幕号")}, "row", "column", "target_window", "target_program", "target_screen"),
		action("filter_table", "对 ALV 单列设置等值筛选。需指定标准筛选弹窗中的输入框路径及标题", Result{"column": col, "filter_value": str("等值条件"), "input_id": id, "title": str("筛选弹窗标题")}, "column", "filter_value", "input_id", "title"),
		action("sort_table", "按 ALV 技术列排序", Result{"column": col, "direction": str("asc 或 desc")}, "column", "direction"),
		action("select_layout", "在已打开的布局选择弹窗中双击唯一匹配的布局行，核验主表列顺序。control_id 为弹窗表", Result{"title": str("布局弹窗标题"), "column": col, "layout": str("布局技术名"), "table_id": id, "expected_columns": list("应用后的主表技术列名")}, "title", "column", "layout", "table_id", "expected_columns"),
		action("navigate_tree", "按节点键选择树节点", Result{"node_key": str("精确节点键，保留前导空格")}, "node_key"),
		action("select_menu", "按精确菜单文字选择菜单并核验目标画面，可能改变业务状态，建议询问", Result{"label": str("精确菜单文字"), "target_window": str("目标 wnd[n]"), "target_program": str("目标程序"), "target_screen": property("integer", "目标屏幕号")}, "label", "target_window", "target_program", "target_screen"),
	}
}

func windowID(s string) bool {
	if !strings.HasPrefix(s, "wnd[") || !strings.HasSuffix(s, "]") {
		return false
	}
	n, e := strconv.ParseUint(s[4:len(s)-1], 10, 31)
	return e == nil && strconv.FormatUint(n, 10) == s[4:len(s)-1]
}
func control(b *binding, id, win, kind string) (node, error) {
	id = strings.TrimPrefix(id, b.id.id+"/")
	bad := fail("CONTROL_MISMATCH", "控件身份不符")
	if !windowID(win) || !strings.HasPrefix(id, win+"/") || strings.Contains(id, "..") || strings.Contains(id, "/wnd[") {
		return nil, bad
	}
	x, e := find(b.sess, id)
	if e != nil {
		return nil, e
	}
	typ := text(x, "Type")
	if typ == "GuiShell" {
		typ = "Gui" + text(x, "SubType")
	}
	if text(x, "Id") != b.id.id+"/"+id || typ != kind {
		x.release()
		return nil, bad
	}
	return x, nil
}
func samePage(a, b Result) bool {
	for _, k := range []string{"active_window", "transaction", "program", "screen_number", "title"} {
		if a[k] != b[k] {
			return false
		}
	}
	return true
}
func reached(p Result, win, prog string, sn int) bool {
	v, e := strconv.Atoi(fmt.Sprint(p["screen_number"]))
	return e == nil && v == sn && p["active_window"] == win && p["program"] == prog
}
func (c *controller) interact(n string, a args) Result {
	bad := Failure("INVALID_ARGUMENT", "参数无效")
	for _, v := range a.strings {
		if len(v) > 2048 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return bad
		}
	}
	seen := map[string]bool{}
	for _, v := range a.columns {
		if seen[v] || strings.TrimSpace(v) == "" || len(v) > 512 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return bad
		}
		seen[v] = true
	}
	if len(a.columns) > 100 {
		return bad
	}
	switch n {
	case "sap_select_layout", "sap_select_table_rows", "sap_set_multi_selection":
		if len(a.columns) == 0 {
			return bad
		}
	case "sap_wait_for_screen":
		if !windowID(a.s("window")) || !transactionID.MatchString(a.s("transaction")) {
			return bad
		}
	case "sap_open_table_cell", "sap_select_menu":
		if !windowID(a.s("target_window")) || !programID.MatchString(a.s("target_program")) {
			return bad
		}
	case "sap_sort_table":
		if a.s("direction") != "asc" && a.s("direction") != "desc" {
			return bad
		}
	}
	if c.binding == nil {
		return Failure("NOT_CONNECTED", "请先绑定会话")
	}
	b := c.binding
	for _, key := range []string{"control_id", "table_id", "input_id"} {
		if v := a.s(key); v != "" {
			a.strings[key] = strings.TrimPrefix(v, b.id.id+"/")
		}
	}
	if n == "sap_wait_for_screen" {
		return c.awaitPage(b, a)
	}
	if d := c.checkAction(n); d != nil {
		return d
	}
	before, e := c.stablePage(b)
	if e != nil {
		return failure(e)
	}
	win := fmt.Sprint(before["active_window"])
	if n == "sap_inspect_context" {
		return c.pageContext(b, before)
	}
	if win != "wnd[0]" && (n == "sap_select_menu" || n == "sap_filter_table") {
		return bad
	}
	if win == "wnd[0]" && (n == "sap_handle_dialog" || n == "sap_select_layout" || n == "sap_set_multi_selection") {
		return bad
	}
	if (n == "sap_handle_dialog" || n == "sap_select_layout") && a.s("title") != before["title"] {
		return Failure("DIALOG_MISMATCH", "请核对弹窗")
	}
	if n == "sap_handle_dialog" || n == "sap_select_layout" || n == "sap_set_multi_selection" {
		w, e := obj(b.sess, get, "ActiveWindow")
		if e != nil {
			return failure(e)
		}
		modal := text(w, "Type") == "GuiModalWindow" && text(w, "Id") == b.id.id+"/"+win
		w.release()
		if !modal {
			return Failure("DIALOG_MISMATCH", "无法核实活动窗口为当前会话的模态窗口")
		}
	}
	kind := map[string]string{"sap_select_dropdown": "GuiComboBox", "sap_select_radio": "GuiRadioButton", "sap_select_tab": "GuiTab", "sap_handle_dialog": "GuiButton", "sap_select_menu": "GuiMenu", "sap_navigate_tree": "GuiTree", "sap_set_multi_selection": "GuiTableControl"}[n]
	if kind == "" {
		kind = "GuiGridView"
	}
	id := a.s("control_id")
	x, e := control(b, id, win, kind)
	if e != nil {
		return failure(e)
	}
	defer x.release()
	valid := func() bool {
		p, e := c.reportScreen(b)
		return e == nil && samePage(before, p) && text(x, "Id") == b.id.id+"/"+strings.TrimPrefix(id, b.id.id+"/") && !c.locked()
	}
	if !valid() {
		return Failure("SCREEN_CHANGED", "画面变化")
	}
	uncertain := Failure("RESULT_UNVERIFIED", "请在 SAP 核实结果，勿重复执行")
	uncertain["partial"] = true
	switch n {
	case "sap_select_dropdown":
		e = do(x, set, "Key", a.s("option_key"))
	case "sap_select_radio", "sap_select_tab":
		e = do(x, call, "Select")
	case "sap_navigate_tree":
		e = do(x, call, "SelectNode", a.s("node_key"))
	case "sap_handle_dialog", "sap_select_menu":
		if text(x, "Text") != a.s("label") {
			return Failure("CONTROL_MISMATCH", "文字不符")
		}
		if !valid() {
			return Failure("SCREEN_CHANGED", "画面变化")
		}
		if n == "sap_handle_dialog" {
			e = do(x, call, "Press")
		} else {
			e = do(x, call, "Select")
		}
	case "sap_set_multi_selection":
		return fillMulti(b, x, a, valid)
	default:
		return c.gridAction(b, x, n, a, before, valid)
	}
	if e != nil {
		return uncertain
	}
	after, e := c.reportScreen(b)
	if e != nil || statusError(after) {
		return uncertain
	}
	switch n {
	case "sap_handle_dialog":
		index, e := strconv.Atoi(win[4 : len(win)-1])
		if e != nil || index < 1 || after["active_window"] != fmt.Sprintf("wnd[%d]", index-1) {
			return uncertain
		}
	case "sap_select_menu":
		if samePage(before, after) || !reached(after, a.s("target_window"), a.s("target_program"), a.i("target_screen")) {
			return uncertain
		}
	default:
		if !samePage(before, after) {
			return uncertain
		}
		y, e := control(b, id, win, kind)
		if e != nil {
			return uncertain
		}
		defer y.release()
		switch n {
		case "sap_select_dropdown":
			if text(y, "Key") != a.s("option_key") {
				return uncertain
			}
		case "sap_select_radio":
			if v, e := scalar(y, get, "Selected"); e != nil || v != true {
				return uncertain
			}
		case "sap_navigate_tree":
			if text(y, "SelectedNode") != a.s("node_key") {
				return uncertain
			}
		case "sap_select_tab":
			p, e := obj(y, get, "Parent")
			if e != nil {
				return uncertain
			}
			defer p.release()
			tab, e := obj(p, get, "SelectedTab")
			if e != nil {
				return uncertain
			}
			defer tab.release()
			if text(tab, "Id") != text(y, "Id") {
				return uncertain
			}
		}
	}
	after["matched"] = true
	return Success(after)
}
func statusError(r Result) bool {
	return r["message_type"] == "E" || r["message_type"] == "A" || r["message_type"] == "X"
}
func (c *controller) stablePage(b *binding) (Result, error) {
	if e := c.check(); e != nil {
		return nil, e
	}
	if c.binding != b {
		return nil, fail("SESSION_CHANGED", "会话变化")
	}
	return screen(b.sess)
}
func (c *controller) awaitPage(b *binding, a args) Result {
	seconds, ok := a.integers["wait_seconds"]
	if !ok {
		seconds = 5
	}
	end := time.Now().Add(time.Duration(seconds) * time.Second)
	for {
		busy, e := scalar(b.sess, get, "Busy")
		if e != nil {
			return failure(e)
		}
		if busy == false {
			p, e := c.stablePage(b)
			if e != nil {
				return failure(e)
			}
			if statusError(p) {
				return Failure("SAP_ERROR", "SAP 错误")
			}
			if p["transaction"] == a.s("transaction") && reached(p, a.s("window"), fmt.Sprint(p["program"]), a.i("screen_number")) {
				p["ready"] = true
				return Success(p)
			}
			if p["active_window"] != "wnd[0]" && p["active_window"] != a.s("window") {
				return Failure("UNEXPECTED_DIALOG", "意外弹窗")
			}
		}
		if !time.Now().Before(end) {
			return Failure("SCREEN_TIMEOUT", "等待超时")
		}
		pause(min(100*time.Millisecond, time.Until(end)))
	}
}

func (c *controller) pageContext(b *binding, before Result) Result {
	win := fmt.Sprint(before["active_window"])
	root, e := obj(b.sess, get, "ActiveWindow")
	if e != nil {
		return failure(e)
	}
	defer root.release()
	if text(root, "Id") != b.id.id+"/"+win {
		return Failure("SCREEN_CHANGED", "窗口已变化")
	}
	r := inspectTree(root, "sap_get_screen_tree", "")
	for k, v := range before {
		r[k] = v
	}
	r["system"] = b.id.system
	r["client"] = b.id.client
	r["popup"] = win != "wnd[0]"
	reason := selectionReason(b, before)
	r["selection_screen"] = reason == ""
	if reason != "" && fmt.Sprint(before["screen_number"]) == "1000" {
		r["filter_reason"] = reason
	}
	if after, e := c.stablePage(b); e != nil || !samePage(before, after) {
		return Failure("SCREEN_CHANGED", "画面变化")
	}
	return Success(r)
}
