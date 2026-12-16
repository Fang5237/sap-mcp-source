package sap

import (
	"fmt"
	"strings"
	"time"
)

func extensions() []Spec {
	job := Result{"job_id": str("当前客户端的导出任务编号")}
	return []Spec{
		tool("check_query_fields", "一次核对已配置报表的筛选条件，仅返回 matched、empty 和失败字段，不发送原值。优先使用填写结果，禁止逐项回读。", true, false, Result{"fields": Result{"type": "object", "additionalProperties": str("期望文本"), "minProperties": 1, "maxProperties": 100}}, "fields"),
		tool("read_fields", "返回选定的多个原值，工具权限由客户端决定。普通查询请用 sap_check_query_fields。", true, false, Result{"field_ids": Result{"type": "array", "items": str("字段路径"), "minItems": 1, "maxItems": 20, "uniqueItems": true}}, "field_ids"),
		tool("get_screen_tree", "查看活动窗口控件结构，不返回文本和值", true, false, controlParams(false)),
		tool("find_control", "按关联标签、名称、技术路径或类型搜索，按匹配程度列出候选，不返回原文", true, false, controlParams(true), "query"),
		tool("get_status_bar", "查看状态消息类别和编号", true, false, nil),
		tool("get_popup", "检查是否有活动弹窗，不返回内容", true, false, nil),
		tool("list_tables", "查找当前窗口表格", true, false, controlParams(false)),
		tool("get_selection_screen", "列出筛选字段和复选框", true, false, controlParams(false)),
		tool("wait_ready", "等待当前会话就绪", true, false, nil),
		tool("get_table_summary", "查看表格行数和技术列名", true, false, Result{"table_id": str("表格路径")}, "table_id"),
		tool("export_excel", "仅调用一次，随后用 sap_get_export_status 等待同一 job_id。completed 时报告文件名和行数并停止，禁止重复查询或导出", false, false, Result{"table_id": str("表格路径"), "columns": Result{"type": "array", "items": str("列名")}, "start_row": property("integer", "首行，从0开始"), "max_rows": property("integer", "最多行数，默认全部")}, "table_id"),
		tool("get_export_status", "等待原任务，running 继续等待同一编号，终态立即停止。查看本次导出进度，仅 completed 且含 file_name 表示成功，failed 时查看 failure_code", true, false, Result{"job_id": job["job_id"], "wait_seconds": Result{"type": "integer", "minimum": 0, "maximum": 20, "default": 20, "description": "等待秒数，0 立即返回"}}, "job_id"), tool("cancel_export", "停止本次导出并清理临时文件", false, false, job, "job_id"),
		tool("list_query_templates", "列出内置查询模板", true, false, nil),
		tool("run_query_template", "辅助查询模式下检查结构，工具权限由客户端决定。SU3 请用 su3_structure，从主菜单进入并返回。流程中断请人工核对，勿自动重试。", false, false, Result{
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
		id := a.s("job_id")
		if n == "sap_get_export_status" {
			wait, ok := a.integers["wait_seconds"]
			if !ok {
				wait = 20
			}
			until := time.Now().Add(time.Duration(wait) * time.Second)
			for time.Now().Before(until) {
				if c.job == nil || c.job.id != id {
					r, ok := loadRecord(id)
					if !ok || r.State != "running" {
						break
					}
					pump()
					time.Sleep(min(200*time.Millisecond, time.Until(until)))
					continue
				}
				if c.job.state != "running" {
					break
				}
				pump()
				c.advance()
			}
		}
		return c.jobStatus(id, n == "sap_cancel_export")
	}
	if e := c.check(); e != nil {
		return failure(e)
	}
	s := c.binding.sess
	switch n {
	case "sap_check_query_fields":
		return c.checkFields(a)
	case "sap_read_fields":
		return c.readFields(a)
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
