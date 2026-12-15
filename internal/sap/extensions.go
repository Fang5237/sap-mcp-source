package sap

import (
	"fmt"
	"strings"
)

func extensions() []Spec {
	job := Result{"job_id": str("当前客户端的导出任务编号")}
	return []Spec{
		tool("get_screen_tree", "查看活动窗口控件结构，不返回文本和值", true, false, controlParams(false)),
		tool("find_control", "按关联标签、名称、技术路径或类型搜索，按匹配程度列出候选，不返回原文", true, false, controlParams(true), "query"),
		tool("get_status_bar", "查看状态消息类别和编号", true, false, nil),
		tool("get_popup", "检查是否有活动弹窗，不返回内容", true, false, nil),
		tool("list_tables", "查找当前窗口表格", true, false, controlParams(false)),
		tool("get_selection_screen", "列出筛选字段和复选框", true, false, controlParams(false)),
		tool("wait_ready", "等待当前会话就绪", true, false, nil),
		tool("get_table_summary", "查看表格行数和技术列名", true, false, Result{"table_id": str("表格路径")}, "table_id"),
		tool("export_excel", "确认后在本机导出表格，轮询进度，不向 AI 返回单元格", false, false, Result{"table_id": str("表格路径"), "columns": Result{"type": "array", "items": str("列名")}, "start_row": property("integer", "首行，从0开始"), "max_rows": property("integer", "最多行数，默认全部")}, "table_id"),
		tool("get_export_status", "查看本次导出进度，仅 completed 且含 file_name 表示成功，failed 时查看 failure_code", true, false, job, "job_id"), tool("cancel_export", "停止本次导出并清理临时文件", false, false, job, "job_id"),
		tool("list_query_templates", "列出内置查询模板", true, false, nil),
		tool("run_query_template", "辅助查询模式下免确认检查结构。SU3 请用 su3_structure，从主菜单进入并返回。流程中断请人工核对，勿自动重试。", false, false, Result{
			"template_id": Result{"type": "string", "enum": []string{"selection_overview", "table_inventory", "su3_structure"},
				"description": "当前筛选字段与表格结构用 selection_overview，行数和技术列名用 table_inventory，从主菜单检查个人设置页面结构并返回用 su3_structure"},
		}, "template_id"),
	}
}
func (c *controller) extension(n string, a args) Result {
	switch n {
	case "sap_list_query_templates":
		return Success(Result{"templates": []Result{{"id": "selection_overview", "name": "当前查询条件与表格结构"}, {"id": "table_inventory", "name": "汇总当前窗口各表行数和技术列名"}, {"id": "su3_structure", "name": "从 SAP 主菜单进入 SU3，检查字段结构并返回，不读值"}}})
	case "sap_get_export_status", "sap_cancel_export":
		return c.jobStatus(a.s("job_id"), n == "sap_cancel_export")
	}
	if e := c.check(); e != nil {
		return failure(e)
	}
	s := c.binding.sess
	switch n {
	case "sap_wait_ready":
		return Success(Result{"ready": true})
	case "sap_get_table_summary":
		a.columnsOnly = true
		r, e := readTable(s, a)
		if e != nil {
			return failure(e)
		}
		return Success(r)
	case "sap_export_excel":
		return c.startExport(a)
	case "sap_get_status_bar", "sap_get_popup":
		r, e := screen(s)
		if e != nil {
			return failure(e)
		}
		r["popup"] = !strings.HasSuffix(fmt.Sprint(r["active_window"]), "wnd[0]")
		return Success(r)
	case "sap_run_query_template":
		switch a.s("template_id") {
		case "su3_structure":
			return c.su3Structure()
		case "selection_overview", "table_inventory":
		default:
			return Failure("UNKNOWN_TEMPLATE", "模板未验证")
		}
	}
	root, e := obj(s, get, "ActiveWindow")
	if e != nil {
		return failure(e)
	}
	defer root.release()
	if n == "sap_run_query_template" {
		if a.s("template_id") == "table_inventory" {
			return c.inventory(root)
		}
		r := inspectTree(root, "sap_get_selection_screen", "")
		tables := inspectTree(root, "sap_list_tables", "")
		all := append(r["controls"].([]Result), tables["controls"].([]Result)...)
		r["controls"] = all
		r["count"] = len(all)
		delete(r, "next_offset")
		delete(r, "has_more")
		r["scan_incomplete"] = r["scan_incomplete"] == true || tables["scan_incomplete"] == true
		r["truncated"] = r["truncated"] == true || tables["truncated"] == true
		return r
	}
	return controlPage(root, n, a.s("query"), a.i("offset"), a.i("page_size"))
}

func (c *controller) inventory(root node) Result {
	fp, e := c.fingerprint()
	if e != nil {
		return failure(e)
	}
	scan := inspectTree(root, "sap_list_tables", "")
	tables := scan["controls"].([]Result)
	results := []Result{}
	for _, t := range tables[:min(20, len(tables))] {
		if c.locked() {
			return blocked()
		}
		if now, e := c.fingerprint(); e != nil || now != fp {
			return Failure("SCREEN_CHANGED", "画面已变化")
		}
		a := args{columnsOnly: true, strings: map[string]string{"table_id": t["id"].(string)}}
		r, e := readTable(c.binding.sess, a)
		if e != nil {
			return failure(e)
		}
		results = append(results, r)
	}
	return Success(Result{"tables": results, "count": len(results), "truncated": len(tables) > 20 || scan["truncated"] == true})
}
