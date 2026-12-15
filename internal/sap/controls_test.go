package sap

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestControlSearchThroughPolicy(t *testing.T) {
	c, _ := tableController(t)
	orig := c.binding.sess
	field := func(id, label string) node {
		base := mockProps(Result{"Type": "GuiCTextField", "Id": "app/con[0]/wnd[0]/usr/" + id, "Required": true, "LeftLabel": mockProps(Result{"Type": "GuiLabel", "Text": label})})
		return fake(func(m int16, k string, a ...any) (any, error) {
			if k == "Text" || k == "Value" || m == set {
				t.Fatal("field access", k)
			}
			return base.invoke(m, k, a...)
		})
	}
	root := mockProps(Result{"Id": "wnd[0]", "Type": "GuiMainWindow", "Children": collectionOf(field("txtA", "销售公司代码"), field("txtB", "公司 代码："), field("txtS-LOW", "公司代码"), field("txtS-HIGH", "公司代码"), mockProps(Result{"Id": "private", "Type": "GuiPasswordField", "Text": "公司代码"}), mockProps(Result{"Type": "GuiLabel", "Id": "lbl", "Text": "private"}), mockProps(Result{"Id": "grid", "Type": "GuiGridView", "Children": collectionOf(field("private", "公司代码"))}))})
	c.binding.sess = fake(func(m int16, k string, a ...any) (any, error) {
		if k == "ActiveWindow" {
			return root, nil
		}
		return orig.invoke(m, k, a...)
	})
	invoke := func(name string, v Result) Result {
		b, _ := json.Marshal(v)
		r := c.secure(Request{name, b})
		if strings.Contains(fmt.Sprint(r), "private") || strings.Contains(fmt.Sprint(r), "公司") {
			t.Fatal(r)
		}
		return r
	}
	for i, kind := range []string{"exact", "exact", "normalized", "partial"} {
		r := invoke("sap_find_control", Result{"query": "公司代码", "page_size": 1, "offset": i})
		if r["count"] != 1 || r["has_more"] != (i < 3) || i < 3 && r["next_offset"] != i+1 || i == 3 && r["next_offset"] != nil {
			t.Fatal(r)
		}
		row := r["controls"].([]Result)[0]
		if row["required"] != true || row["match_kind"] != kind || row["id"] != "wnd[0]/usr/"+[]string{"txtS-LOW", "txtS-HIGH", "txtB", "txtA"}[i] {
			t.Fatal(row)
		}
	}
	r := invoke("sap_get_selection_screen", Result{})
	if r["count"] != 4 || r["controls"].([]Result)[2]["range_role"] != "low" || r["controls"].([]Result)[3]["range_role"] != "high" {
		t.Fatal(r)
	}
	for _, v := range []Result{{"query": "： "}, {"query": "x", "page_size": 0}, {"query": "x", "page_size": 251}, {"query": "x", "offset": -1}, {"query": strings.Repeat("a", 513)}} {
		if r := invoke("sap_find_control", v); r["code"] != "INVALID_ARGUMENT" {
			t.Fatal(r)
		}
	}
	if r := invoke("sap_find_control", Result{"query": "private"}); r["count"] != 0 {
		t.Fatal(r)
	}
	if r := invoke("sap_find_control", Result{"query": "ＴＸＴＳ"}); r["count"] != 2 {
		t.Fatal(r)
	}
}
func TestControlScanLimits(t *testing.T) {
	list := []any{}
	for i := 0; i < 820; i++ {
		list = append(list, mockProps(Result{"Id": fmt.Sprintf("wnd[0]/%s/%d", strings.Repeat("x", 1000), i), "Type": "GuiButton"}))
	}
	root := mockProps(Result{"Children": collectionOf(list...)})
	total := 0
	for {
		r := controlPage(root, "sap_get_screen_tree", "", total, 250)
		b, _ := json.Marshal(r)
		if len(b) > 129<<10 || r["scan_incomplete"] != true || r["count"] == 0 {
			t.Fatal(len(b), r["count"])
		}
		for _, row := range r["controls"].([]Result) {
			if !strings.HasSuffix(row["id"].(string), fmt.Sprintf("/%d", total)) {
				t.Fatal(total)
			}
			total++
		}
		if r["has_more"] != true {
			break
		}
		if r["next_offset"] != total {
			t.Fatal(total)
		}
	}
	if total != 799 {
		t.Fatal(total)
	}
}
