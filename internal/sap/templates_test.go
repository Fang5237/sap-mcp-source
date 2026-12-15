package sap

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestTemplates(t *testing.T) {
	c, g := tableController(t)
	orig := c.binding.sess
	c.binding.sess = fake(func(m int16, k string, a ...any) (any, error) {
		if k == "ActiveWindow" {
			return mockProps(Result{"Id": "wnd[0]", "Text": "private", "Children": collectionOf(mockProps(Result{"Type": "GuiGridView", "Id": "grid"}), mockProps(Result{"Id": "field", "Type": "GuiTextField", "Text": "private"}))}), nil
		}
		return orig.invoke(m, k, a...)
	})
	calls := 0
	c.confirm = func(body string) bool {
		if strings.Contains(body, "private") || !strings.Contains(body, c.channel) {
			t.Fatal("confirmation")
		}
		calls++
		return calls <= 2
	}
	run := func(id string) Result {
		b, _ := json.Marshal(Result{"template_id": id})
		return c.secure(Request{"sap_run_query_template", b})
	}
	if r := run("unknown"); r["code"] != "UNKNOWN_TEMPLATE" {
		t.Fatal(r)
	}
	if r := run("selection_overview"); r["count"] != 2 || strings.Contains(fmt.Sprint(r), "private") {
		t.Fatal(r)
	}
	r := run("table_inventory")
	if r["count"] != 1 || r["tables"].([]Result)[0]["total_rows"] != 23 || g.reads != 0 || calls != 2 {
		t.Fatal(r)
	}
	if r = run("table_inventory"); r["code"] != "CONSENT_DENIED" || calls != 3 {
		t.Fatal(r)
	}
}
