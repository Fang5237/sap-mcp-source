package sap

import (
	"encoding/json"
	"strings"
	"testing"
)

func tableController(t *testing.T) (*controller, *fixture) {
	f := fixtureSAP(t)
	g := &fixture{rows: 23, height: 5, bad: -1}
	f.sess = fake(func(m int16, k string, a ...any) (any, error) {
		if k == "FindById" && a[0] == "grid" {
			return g.grid(), nil
		}
		return f.invoke(m, k, a...)
	})
	f.c.readonly = func() bool { return false }
	if r := f.c.secure(Request{"sap_connect_existing", nil}); r["ok"] != true {
		t.Fatal(r)
	}
	return f.c, g
}
func TestTableConsent(t *testing.T) {
	c, g := tableController(t)
	calls := 0
	c.confirm = func(string) bool { calls++; return calls == 1 }
	run := func(a Result) Result {
		a["table_id"] = "grid"
		b, _ := json.Marshal(a)
		return c.secure(Request{"sap_read_table", b})
	}
	if r := run(Result{}); r["data"] != nil || r["details_withheld"] != true || g.reads != 0 {
		t.Fatal(r)
	}
	if r := run(Result{"include_details": true}); r["code"] != "SELECT_RANGE" {
		t.Fatal(r)
	}
	a := Result{"include_details": true, "columns": []string{"MATNR"}, "start_row": 1, "max_rows": 2}
	r := run(a)
	if r["rows_returned"] != 2 || g.reads != 2 {
		t.Fatal(r, g.reads)
	}
	if r = run(a); r["code"] != "CONSENT_DENIED" || g.reads != 2 || calls != 2 {
		t.Fatal(r)
	}
}
func TestModeChangedDuringConfirmation(t *testing.T) {
	c, _ := tableController(t)
	c.binding.owned = true
	locked := false
	c.readonly = func() bool { return locked }
	c.confirm = func(string) bool { locked = true; return true }
	if r := c.secure(Request{"sap_disconnect", nil}); r["code"] != "READ_ONLY" || c.binding == nil {
		t.Fatal(r)
	}
}
func TestPrivateOutput(t *testing.T) {
	b, _ := json.Marshal(publicResult(Result{"error": "private", "connections": []Result{{"description": "private", "sessions": []Result{{"user": "private", "unknown": "private"}}}}, "column_info": []Result{{"title": "private"}}, "instances": []process{{Title: "private"}}, "data": []Result{{"value": "private"}}}))
	if strings.Contains(string(b), "private") {
		t.Fatal(string(b))
	}
}
