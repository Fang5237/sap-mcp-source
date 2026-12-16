// Package sap implements the SAP GUI tool contract and the single-threaded session controller.
package sap

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

const Version = "2.0.0-rc.2"
const Name = "sap-gui-stable"

type Result = map[string]any
type Request struct {
	Name string
	Args json.RawMessage
}

type Spec struct {
	Name, Description     string
	Schema                Result
	ReadOnly, Destructive bool
}

func property(t, desc string, def ...any) Result {
	p := Result{"type": t, "description": desc}
	if len(def) > 0 {
		p["default"] = def[0]
	}
	if t == "integer" {
		p["minimum"] = 0
		p["maximum"] = 2147483647
	}
	return p
}
func tool(name, desc string, read, destructive bool, props Result, required ...string) Spec {
	if props == nil {
		props = Result{}
	}
	schema := Result{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return Spec{"sap_" + name, desc, schema, read, destructive}
}
func str(desc string) Result { return property("string", desc) }
func legacyTools() []Spec {
	return []Spec{
		tool("health_check", "检查 SAP GUI 进程、权限、COM、脚本及登录状态。首次使用或连接故障时先调用。", true, false, nil),
		tool("list_instances", "列出 SAP GUI 进程、可见窗口及权限级别。", true, false, nil),
		tool("list_connections", "列出系统、连接、会话和占用状态。优先选择已登录且未占用的会话。", true, false, nil),
		tool("connect", "按 SAP Logon 的完整系统描述新建连接。优先使用 sap_connect_existing。只在用户明确要求登录时调用，凭据从本地读取，勿在聊天中索取密码。", false, false, Result{
			"system_description": str("SAP Logon 中的系统描述"), "engine_index": property("integer", "引擎序号", 0), "client": str("客户端，如 100"), "user": str("SAP 用户名"), "language": str("登录语言，例如 ZH"), "password": Result{"type": "string", "description": "仅兼容旧接口。请省略并使用本地凭据。", "writeOnly": true}}, "system_description"),
		tool("connect_existing", "独占绑定指定已有窗口，索引来自 sap_list_connections。从 0 开始，不会自动切换到其他窗口。", false, false, Result{
			"engine_index": property("integer", "脚本引擎序号", 0), "connection_index": property("integer", "连接序号", 0), "session_index": property("integer", "会话序号", 0)}),
		tool("disconnect", "解除当前绑定。只关闭本服务新建且仍能确认身份的会话，手动打开的窗口保留。", false, true, nil),
		tool("get_session_info", "获取当前系统、客户端、用户、事务码及会话号。", true, false, nil),
		tool("get_screen_info", "读取当前窗口、标题、程序、屏幕号和 SAP 状态栏消息。", true, false, nil),
		tool("execute_transaction", "从主菜单打开已启用的纯查询报表请直接传事务码，例如 ZDEMO01。匹配本机规则时免确认，已在筛选页时保留条件。其他事务逐次确认。仅检查 SU3 结构并返回主菜单请用 sap_run_query_template 的 su3_structure。/n 在当前窗口打开，/o 请求新窗口。切换前确认未保存内容。", false, true, Result{"tcode": str("事务码或 SAP 命令")}, "tcode"),
		tool("send_key", "已启用查询规则的标准筛选页填好后直接发 F8 一次，不另发 ENTER 或重复点击。向指定窗口发送按键，如 ENTER、BACK、EXECUTE、F1~F12、CTRL+F1、SHIFT+F1 或数字 VKey。保存需用户明确授权。", false, true, Result{"key": str("按键名称或 VKey 数字字符串"), "window": property("string", "目标窗口", "wnd[0]")}, "key"),
		tool("read_field", "普通查询用 sap_check_query_fields，不要逐项读取。需多项原值用 sap_read_fields。读取字段的原始显示值，保留前导零。不能读取密码。", true, false, Result{"field_id": str("字段路径，例如 wnd[0]/usr/ctxtMATNR")}, "field_id"),
		tool("set_field", "填写一个字段，已授权条件返回 matched 和 empty，无需读回。已启用的查询规则仅限已核实的筛选框免确认。", false, false, Result{"field_id": str("字段路径"), "value": str("目标文本，保留前导零")}, "field_id", "value"),
		tool("set_batch_fields", "已启用查询规则的报表优先批量填写已核实的 LOW/HIGH 筛选框，无需逐项确认。依次填写多个字段，失败时停止并返回已完成字段。查看 set 中的 matched 和 empty，不要逐项读取或重试。", false, false, Result{"fields": Result{"type": "object", "additionalProperties": Result{"type": "string"}, "minProperties": 1, "description": "字段路径到文本的映射"}}, "fields"),
		tool("press_button", "点击指定 SAP 按钮。保存、提交和过账必须得到用户明确授权。", false, true, Result{"button_id": str("按钮路径，例如 wnd[0]/tbar[1]/btn[8]")}, "button_id"),
		tool("select_checkbox", "设置复选框选中状态。", false, false, Result{"checkbox_id": str("复选框路径"), "selected": property("boolean", "是否选中", true)}, "checkbox_id"),
		tool("read_table", "读取 ALV Grid 或经典表格。先用 columns_only 获取列，再按 columns 选列、用 next_start_row 分页。会滚动表格，尽量还原位置。", true, false, Result{
			"table_id": str("控件路径，例如 wnd[0]/usr/cntlGRID1/shellcont/shell"), "max_rows": property("integer", "本页最多读取的行数", 1000), "start_row": property("integer", "起始绝对行号，从 0 开始", 0), "columns_only": property("boolean", "仅返回列和行数", false), "columns": Result{"type": "array", "items": Result{"type": "string"}, "description": "列技术名数组，省略表示全部"}}, "table_id"),
	}
}

func Success(x Result) Result {
	if x == nil {
		x = Result{}
	}
	x["ok"] = true
	return x
}
func Failure(code, message string) Result { return Result{"ok": false, "code": code, "error": message} }

type fault struct{ code, message string }

func (f *fault) Error() string    { return f.message }
func fail(code, msg string) error { return &fault{code, msg} }
func invalid(msg string) error    { return fail("INVALID_ARGUMENT", msg) }

type args struct {
	button                         *buttonSnapshot // Local only, never populated from MCP arguments.
	strings                        map[string]string
	integers                       map[string]int
	fields                         []field
	selected, columnsOnly, details bool
	columns                        []string
}
type field struct{ id, value string }

func (a args) s(k string) string { return a.strings[k] }
func (a args) i(k string) int    { return a.integers[k] }
func object(b []byte, fn func(string, json.RawMessage) error) error {
	d := json.NewDecoder(bytes.NewReader(b))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return invalid("参数必须为 JSON 对象。")
	}
	seen := map[string]bool{}
	for d.More() {
		t, e := d.Token()
		k, ok := t.(string)
		if e != nil || !ok || seen[k] || strings.IndexByte(k, 0) >= 0 {
			return invalid("参数名重复或无效。")
		}
		seen[k] = true
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return invalid("参数 JSON 无效。")
		}
		if e = fn(k, v); e != nil {
			return e
		}
	}
	if _, e := d.Token(); e != nil {
		return invalid("JSON 对象不完整。")
	}
	return nil
}
func parse(req Request) (args, error) {
	a := args{strings: map[string]string{"window": "wnd[0]"}, integers: map[string]int{"max_rows": 1000}, selected: true}
	if req.Name == "sap_export_excel" {
		a.integers["max_rows"] = 2147483647
	}
	var spec Spec
	for _, s := range Tools() {
		if req.Name == s.Name {
			spec = s
			break
		}
	}
	if spec.Name == "" {
		return a, invalid("工具不存在。")
	}
	props := spec.Schema["properties"].(Result)
	required, _ := spec.Schema["required"].([]string)
	present := map[string]bool{}
	raw := req.Args
	if len(raw) == 0 || string(raw) == "null" {
		raw = []byte("{}")
	}
	if !json.Valid(raw) {
		return a, invalid("参数 JSON 无效。")
	}
	err := object(raw, func(k string, v json.RawMessage) error {
		p, ok := props[k].(Result)
		if !ok {
			return invalid("存在未声明的参数。")
		}
		if string(v) == "null" && req.Name == "sap_connect" && k != "system_description" {
			return nil
		}
		bad := invalid("参数类型或取值错误，检查 " + k + "。")
		if string(v) == "null" {
			return bad
		}
		present[k] = true
		switch p["type"] {
		case "string":
			var val string
			if json.Unmarshal(v, &val) != nil {
				if k != "key" {
					return bad
				}
				if _, e := strconv.ParseUint(string(v), 10, 16); e != nil {
					return bad
				}
				val = string(v)
			}
			if strings.IndexByte(val, 0) >= 0 || k == "query" && (len(val) > 512 || normalizedControl(val) == "") {
				return bad
			}
			a.strings[k] = val
		case "integer":
			n, e := strconv.ParseInt(string(v), 10, 32)
			if e != nil || n < 0 || k == "page_size" && (n < 1 || n > controlLimit) {
				return bad
			}
			if k == "wait_seconds" && n > 20 {
				return bad
			}
			a.integers[k] = int(n)
		case "boolean":
			var b bool
			if json.Unmarshal(v, &b) != nil {
				return bad
			}
			if k == "include_details" {
				a.details = b
			} else if k == "selected" {
				a.selected = b
			} else {
				a.columnsOnly = b
			}
		case "object":
			err := object(v, func(id string, value json.RawMessage) error {
				var val string
				if strings.TrimSpace(id) == "" || string(value) == "null" || json.Unmarshal(value, &val) != nil || strings.IndexByte(val, 0) >= 0 {
					return bad
				}
				a.fields = append(a.fields, field{id, val})
				return nil
			})
			if err != nil || len(a.fields) == 0 {
				return bad
			}
		case "array":
			if json.Unmarshal(v, &a.columns) != nil {
				return bad
			}
			for _, col := range a.columns {
				if col == "" || strings.IndexByte(col, 0) >= 0 {
					return bad
				}
			}
		}
		return nil
	})
	if err != nil {
		return a, err
	}
	for _, k := range required {
		if !present[k] || (k != "field_ids" && k != "fields" && k != "value" && strings.TrimSpace(a.s(k)) == "") {
			return a, invalid("缺少有效的 " + k + " 参数。")
		}
	}
	if a.s("window") == "" {
		return a, invalid("window 不可为空。")
	}
	return a, nil
}

func keyCode(input string) (int, error) {
	name := strings.ToUpper(strings.TrimSpace(input))
	if n, err := strconv.ParseUint(name, 10, 16); err == nil {
		return int(n), nil
	}
	name = strings.NewReplacer("_", "+", " ", "+").Replace(name)
	aliases := map[string]int{"ENTER": 0, "RETURN": 0, "BACK": 3, "EXECUTE": 8, "EXEC": 8, "SAVE": 11, "CTRL+S": 11, "CANCEL": 12, "ESC": 12, "EXIT": 12, "SHIFT+CTRL+0": 22, "CTRL+SHIFT+0": 22, "SHIFT+F10": 94}
	if n, ok := aliases[name]; ok {
		return n, nil
	}
	for prefix, base := range map[string]int{"F": 0, "SHIFT+F": 12, "CTRL+F": 24, "CTRL+SHIFT+F": 36, "SHIFT+CTRL+F": 36} {
		if strings.HasPrefix(name, prefix) {
			n, err := strconv.Atoi(strings.TrimPrefix(name, prefix))
			if err == nil && n >= 1 && n <= 12 {
				return base + n, nil
			}
		}
	}
	return 0, invalid("无法识别按键，请使用 ENTER、F1 至 F12、组合键或 VKey 数字。")
}
