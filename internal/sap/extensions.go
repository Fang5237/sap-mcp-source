package sap

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func extensions() []Spec {
	job := Result{"job_id": str("当前客户端的导出任务编号")}
	return []Spec{
		tool("get_screen_tree", "查看活动窗口控件结构，不返回文本和值", true, false, nil),
		tool("find_control", "按技术路径或控件类型搜索", true, false, Result{"query": str("搜索词")}, "query"),
		tool("get_status_bar", "查看状态消息类别和编号", true, false, nil),
		tool("get_popup", "检查是否有活动弹窗，不返回内容", true, false, nil),
		tool("list_tables", "查找当前窗口表格", true, false, nil),
		tool("get_selection_screen", "列出筛选字段和复选框", true, false, nil),
		tool("wait_ready", "等待当前会话就绪", true, false, nil),
		tool("get_table_summary", "查看表格行数和技术列名", true, false, Result{"table_id": str("表格路径")}, "table_id"),
		tool("export_excel", "确认后在本机导出表格，轮询进度，不向 AI 返回单元格", false, false, Result{"table_id": str("表格路径"), "columns": Result{"type": "array", "items": str("列名")}, "start_row": property("integer", "首行，从0开始"), "max_rows": property("integer", "最多行数，默认全部")}, "table_id"),
		tool("get_export_status", "查看本次导出进度", true, false, job, "job_id"), tool("cancel_export", "停止本次导出并清理临时文件", false, false, job, "job_id"),
		tool("list_query_templates", "列出内置查询模板", true, false, nil), tool("run_query_template", "本机整组确认后执行已验证的查询步骤", false, false, Result{"template_id": str("模板编号")}, "template_id"),
	}
}
func audit(name string, r Result) {
	if !filepath.IsAbs(Home()) {
		return
	}
	dir := filepath.Join(Home(), "audit")
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	now := time.Now()
	p := filepath.Join(dir, now.Format("2006-01-02")+".jsonl")
	f, e := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return
	}
	defer f.Close()
	json.NewEncoder(f).Encode(Result{"time": now.Format(time.RFC3339), "tool": name, "ok": r["ok"], "code": r["code"]})
}
func inspectTree(root node, mode, q string) Result {
	rows := []Result{}
	seen := 0
	cut := false
	q = strings.ToLower(q)
	deadline := time.Now().Add(8 * time.Second)
	var walk func(node, int)
	walk = func(n node, d int) {
		if seen >= 800 || len(rows) >= 250 || time.Now().After(deadline) {
			cut = true
			return
		}
		seen++
		id, typ := text(n, "Id"), text(n, "Type")
		if i := strings.Index(id, "wnd["); i >= 0 {
			id = id[i:]
		}
		table := typ == "GuiTableControl" || typ == "GuiGridView" || (typ == "GuiShell" && text(n, "SubType") == "GridView")
		show := true
		switch mode {
		case "sap_list_tables":
			show = table
		case "sap_get_selection_screen":
			show = typ == "GuiTextField" || typ == "GuiCTextField" || typ == "GuiCheckBox" || typ == "GuiComboBox" || typ == "GuiRadioButton"
		case "sap_find_control":
			show = strings.Contains(strings.ToLower(id+" "+typ), q)
		}
		if show && id != "" && typ != "GuiPasswordField" {
			rows = append(rows, Result{"id": id, "type": typ, "depth": d})
		}
		if table {
			return
		}
		if d >= 16 {
			cut = true
			return
		}
		list, count, e := collection(n, "Children")
		if e != nil {
			return
		}
		defer list.release()
		for i := 0; i < count; i++ {
			if seen >= 800 || len(rows) >= 250 || time.Now().After(deadline) {
				cut = true
				break
			}
			child, e := item(list, i)
			if e != nil {
				cut = true
				continue
			}
			walk(child, d+1)
			child.release()
		}
	}
	walk(root, 0)
	return Success(Result{"controls": rows, "truncated": cut, "count": len(rows)})
}
func (c *controller) extension(n string, a args) Result {
	switch n {
	case "sap_list_query_templates":
		return Success(Result{"templates": []Result{{"id": "selection_overview", "name": "当前查询条件与表格结构"}, {"id": "table_inventory", "name": "汇总当前窗口各表行数和技术列名"}}})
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
		prompt := "检查当前窗口的筛选字段及表格结构，不填写或执行事务。"
		if a.s("template_id") == "table_inventory" {
			prompt = "检查当前窗口最多 20 个表格的行数和技术列名，不读取单元格值。"
		} else if a.s("template_id") != "selection_overview" {
			return Failure("UNKNOWN_TEMPLATE", "模板未验证")
		}
		if d := c.authorize(n, prompt); d != nil {
			return d
		}
		s = c.binding.sess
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
		r["truncated"] = r["truncated"] == true || tables["truncated"] == true
		return r
	}
	return inspectTree(root, n, a.s("query"))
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
