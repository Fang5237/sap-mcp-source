package permissions

import "sap-gui-stable/internal/sap"

type Mode string

const (
	Default Mode = "default"
	Allow   Mode = "allow"
	Ask     Mode = "ask"
	Deny    Mode = "deny"
)

type Tool struct{ Name, Label, Group, Description string }

// Explicit client preset. New tools require review before automatic approval.
func viewTool(name string) bool {
	switch name {
	case "sap_connect_existing",
		"sap_find_control",
		"sap_get_export_status",
		"sap_get_popup",
		"sap_get_screen_info",
		"sap_get_screen_tree",
		"sap_get_selection_screen",
		"sap_get_session_info",
		"sap_get_status_bar",
		"sap_get_table_summary",
		"sap_health_check",
		"sap_inspect_context",
		"sap_list_connections",
		"sap_list_instances",
		"sap_list_query_templates",
		"sap_list_tables",
		"sap_read_field",
		"sap_read_fields",
		"sap_read_table",
		"sap_wait_for_screen",
		"sap_wait_ready":
		return true
	}
	return false
}

func Catalog() []Tool {
	list := []Tool{
		{"sap_health_check", "检查状态", "基础查询", ""},
		{"sap_get_session_info", "会话信息", "基础查询", ""},
		{"sap_get_screen_info", "屏幕信息", "基础查询", ""},
		{"sap_inspect_context", "当前操作环境", "基础查询", ""},
		{"sap_get_screen_tree", "控件结构", "基础查询", ""},
		{"sap_get_status_bar", "状态栏", "基础查询", ""},
		{"sap_find_control", "查找控件", "基础查询", ""},
		{"sap_get_popup", "检查弹窗", "基础查询", ""},
		{"sap_wait_for_screen", "等待画面", "基础查询", ""},
		{"sap_wait_ready", "等待就绪", "基础查询", ""},
		{"sap_read_field", "读取单个字段", "数据读取", ""},
		{"sap_read_fields", "批量读取字段", "数据读取", ""},
		{"sap_read_table", "读取表格", "数据读取", ""},
		{"sap_list_tables", "表格列表", "数据读取", ""},
		{"sap_get_table_summary", "表格摘要", "数据读取", ""},
		{"sap_get_selection_screen", "读取筛选页面", "数据读取", ""},
		{"sap_get_export_status", "查询导出进度", "数据读取", ""},
		{"sap_list_query_templates", "查询模板列表", "数据读取", ""},
		{"sap_execute_transaction", "切换事务", "报表操作", ""},
		{"sap_check_query_fields", "核验查询条件", "报表操作", ""},
		{"sap_run_query_template", "运行查询模板", "报表操作", ""},
		{"sap_export_excel", "导出Excel", "报表操作", ""},
		{"sap_cancel_export", "取消导出", "报表操作", ""},
		{"sap_select_layout", "选择布局", "报表操作", ""},
		{"sap_sort_table", "表格排序", "报表操作", ""},
		{"sap_filter_table", "筛选表格", "报表操作", ""},
		{"sap_set_batch_fields", "批量填写字段", "报表操作", ""},
		{"sap_set_field", "填写字段", "报表操作", ""},
		{"sap_set_multi_selection", "填写多选条件", "报表操作", ""},
		{"sap_press_button", "点击按钮", "界面交互", ""},
		{"sap_send_key", "发送快捷键", "界面交互", ""},
		{"sap_handle_dialog", "处理弹窗", "界面交互", ""},
		{"sap_select_menu", "选择菜单", "界面交互", ""},
		{"sap_navigate_tree", "操作树节点", "界面交互", ""},
		{"sap_select_checkbox", "勾选复选框", "界面交互", ""},
		{"sap_select_dropdown", "选择下拉项", "界面交互", ""},
		{"sap_select_radio", "选择单选项", "界面交互", ""},
		{"sap_select_tab", "切换标签页", "界面交互", ""},
		{"sap_select_table_rows", "选择表格行", "界面交互", ""},
		{"sap_open_table_cell", "打开单元格", "界面交互", ""},
		{"sap_check_update", "检查更新", "系统管理", ""},
		{"sap_install_update", "安装更新", "系统管理", ""},
		{"sap_update_status", "更新进度", "系统管理", ""},
		{"sap_connect", "新建连接", "系统管理", ""},
		{"sap_connect_existing", "绑定已有会话", "系统管理", ""},
		{"sap_disconnect", "断开连接", "系统管理", ""},
		{"sap_list_instances", "列出实例", "系统管理", ""},
		{"sap_list_connections", "列出连接", "系统管理", ""},
	}
	specs := map[string]string{}
	for _, s := range sap.Tools() {
		specs[s.Name] = s.Description
	}
	for i, t := range list {
		risk := "可能涉及业务信息。"
		switch t.Name {
		case "sap_install_update":
			risk = "需要本机确认。"
		case "sap_check_update", "sap_update_status":
			risk = "更新信息。"
		case "sap_export_excel":
			risk = "写入本地文件。"
		case "sap_cancel_export", "sap_disconnect", "sap_connect_existing":
			risk = "改变会话或任务状态。"
		default:
			if !viewTool(t.Name) {
				risk = "可能改变画面或业务数据，建议询问。"
			}
		}
		list[i].Description = risk + specs[t.Name]
	}
	return list
}
func Preset(name string) map[string]Mode {
	result := map[string]Mode{}
	for _, t := range Catalog() {
		m := Ask
		safe := viewTool(t.Name)
		if safe || t.Name == "sap_check_query_fields" {
			m = Allow
		}
		switch name {
		case "跟随客户端":
			m = Default
		case "严格只读":
			if !safe {
				m = Deny
			}
		case "查询优先":
			if t.Name == "sap_export_excel" {
				m = Allow
			}
		case "推荐配置":
		default:
			return nil
		}
		result[t.Name] = m
	}
	return result
}
