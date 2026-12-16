package sap

import (
	"fmt"
	"strings"
	"unicode"
)

func (c *controller) checkFields(a args) Result {
	if len(a.fields) > 100 {
		return Failure("FIELD_LIMIT", "最多 100 项")
	}
	checks := []Result{}
	allMatched := true
	before, e := c.fingerprint()
	if e != nil {
		return failure(e)
	}
	for _, f := range a.fields {
		r := c.reportAction("verify_filter", args{strings: map[string]string{"field_id": f.id, "value": f.value}})
		if r == nil || r["ok"] != true {
			return Result{"ok": false, "error": "无法核验查询条件", "code": "FILTER_UNAVAILABLE", "failed_field": f.id, "next_action": "stop"}
		}
		allMatched = allMatched && r["matched"] == true
		checks = append(checks, Result{"field_id": f.id, "matched": r["matched"], "empty": r["empty"]})
	}
	if after, e := c.fingerprint(); e != nil || before != after {
		return Failure("SCREEN_CHANGED", "画面已变化")
	}
	out := Success(Result{"checks": checks, "matched": allMatched})
	if !allMatched {
		out["terminal"], out["next_action"] = true, "stop"
	}
	return out
}
func (c *controller) readFields(a args) Result {
	ids := a.columns
	if len(ids) == 0 || len(ids) > 20 {
		return Failure("FIELD_LIMIT", "请选择 1 至 20 项")
	}
	seen := map[string]bool{}
	var lines []string
	for _, id := range ids {
		if seen[id] || strings.TrimSpace(id) == "" || strings.IndexFunc(id, unicode.IsControl) >= 0 {
			return Failure("INVALID_ARGUMENT", "请检查路径")
		}
		seen[id] = true
		lines = append(lines, fmt.Sprintf("%q", id))
	}
	body := "将以下字段原值一次发送给 AI？\n" + strings.Join(lines, "\n")
	if len([]rune(body)) > 650 {
		return Failure("FIELD_LIMIT", "路径过长")
	}
	if d := c.authorize("sap_read_fields", body); d != nil {
		return d
	}
	before, e := c.fingerprint()
	if e != nil {
		return failure(e)
	}
	values := Result{}
	for _, id := range ids {
		r, e := readField(c.binding.sess, id)
		if e != nil {
			return failure(e)
		}
		values[id] = r["value"]
	}
	if after, e := c.fingerprint(); e != nil || after != before {
		return Failure("SCREEN_CHANGED", "画面已变化")
	}
	return Success(Result{"values": values})
}
