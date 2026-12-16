package sap

import (
	"fmt"
	"regexp"
)

var systemID = regexp.MustCompile("^[A-Z0-9]{3}$")
var clientID = regexp.MustCompile("^[0-9]{3}$")
var transactionID = regexp.MustCompile("^(/[A-Z0-9_]+/)?[A-Z0-9_]{1,20}$")
var programID = regexp.MustCompile("^[A-Z0-9_/]{1,40}$")
var reportCheck = regexp.MustCompile(`^wnd\[0\]/usr/chk[A-Z][A-Z0-9_]*$`)
var reportFilter = regexp.MustCompile(`^wnd\[0\]/usr/(ctxt|txt)([A-Z][A-Z0-9_]*-(LOW|HIGH)|P_[A-Z0-9_]+)$`)

var filterMessages = map[string]string{
	"page":           "请核对当前会话、事务和筛选画面，先处理 SAP 弹窗。",
	"field_path":     "当前筛选页不支持该字段路径，请重新查看筛选字段。",
	"field_missing":  "当前画面找不到该筛选字段，请核对字段位置。",
	"field_identity": "字段与当前会话或路径不符，请重新检查画面。",
	"field_type":     "筛选控件类型不符，请核对字段类型。",
	"field_readonly": "筛选字段不可编辑或无法确认可编辑，请检查 SAP 字段状态。",
	"field_read":     "无法读取筛选字段，请在 SAP 中核对。",
	"execute_button": "无法确认可用的执行按钮，请检查当前画面的 F8 按钮。",
}

func unavailable(reason string) Result {
	r := Failure("FILTER_UNAVAILABLE", filterMessages[reason])
	r["filter_reason"] = reason
	return r
}
func selectionReason(b *binding, page Result) string {
	code, _ := page["transaction"].(string)
	p, _ := page["program"].(string)
	if b == nil || !systemID.MatchString(b.id.system) || !clientID.MatchString(b.id.client) || !transactionID.MatchString(code) || len(code) > 20 || code == "SESSION_MANAGER" || page["active_window"] != "wnd[0]" || !programID.MatchString(p) || fmt.Sprint(page["screen_number"]) != "1000" {
		return "page"
	}
	btn, e := find(b.sess, executeReport)
	if e != nil {
		return "execute_button"
	}
	defer btn.release()
	if text(btn, "Id") != b.id.id+"/"+executeReport || !reportExecuteButton(btn) {
		return "execute_button"
	}
	return ""
}
func editable(target node) bool {
	v, e := scalar(target, get, "Changeable")
	return e == nil && v == true
}
