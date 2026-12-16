package sap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func legacyPath() string { return filepath.Join(Home(), "query-reports.json") }
func legacyFixture(t *testing.T, data string) {
	t.Helper()
	if err := os.MkdirAll(Home(), 0700); err != nil {
		t.Fatal(err)
	}
	path := legacyPath()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, e := os.ReadFile(path); e != nil || string(b) != data {
			t.Error("legacy data modified", e)
		}
	})
}
func TestSimulatedZDEMO01SelectionProperties(t *testing.T) {
	for _, data := range []string{`[{"System":"DEV","Client":"800","Code":"ZDEMO01"}]`, `[{"System":"QAS","Client":"600","Code":"ZDEMO01"}]`, `[{"System":"QAS","Client":"800","Code":"ZDEMO01","Disabled":true}]`, `[{"System":"QAS","Client":"800","Code":"ZDEMO01","Program":"ZDEMO01","Fields":["wnd[0]/usr/txtP_OTHER"]}]`, "[", "null", "[]"} {
		t.Run(data, func(t *testing.T) {
			h := newReportHarness(t)
			legacyFixture(t, data)
			h.f.id.system = "QAS"
			h.f.id.client = "800"
			h.f.c.binding.id = h.f.id
			h.page["Transaction"] = "ZDEMO01"
			h.page["Program"] = "ZDEMO01"
			h.button["Tooltip"] = "执行   (F8)"
			fields := Result{}
			for _, name := range []string{"S_BUDAT-LOW", "S_BUDAT-HIGH", "S_VKORG-LOW", "S_VKORG-HIGH"} {
				id := "wnd[0]/usr/ctxt" + name
				fields[id] = "private"
				h.fields[id] = Result{"Id": h.f.id.id + "/" + id, "Type": "GuiCTextField", "Changeable": true, "Text": ""}
			}
			if r := h.run("inspect_context", Result{}); r["selection_screen"] != true {
				t.Fatal(r)
			}
			if r := h.run("set_field", Result{"field_id": "wnd[0]/usr/ctxtS_BUDAT-LOW", "value": "private"}); r["matched"] != true {
				t.Fatal(r)
			}
			if r := h.run("set_batch_fields", Result{"fields": fields}); r["ok"] != true || h.writes != 5 {
				t.Fatal(r)
			}
			if r := h.run("check_query_fields", Result{"fields": fields}); r["matched"] != true {
				t.Fatal(r)
			}
			if r := h.run("send_key", Result{"key": "F8"}); r["ok"] != true || h.presses != 1 {
				t.Fatal(r)
			}
		})
	}
}
func TestBatchFilterDiagnostics(t *testing.T) {
	for _, reason := range []string{"page", "field_type", "field_identity", "field_readonly", "field_read", "field_missing", "execute_button"} {
		t.Run(reason, func(t *testing.T) {
			h := newReportHarness(t)
			id := "wnd[0]/usr/txtP_B"
			p := h.fields[id]
			switch reason {
			case "page":
				h.page["Program"] = ""
			case "field_type":
				p["Type"] = "GuiButton"
			case "field_identity":
				p["Id"] = "other"
			case "field_readonly":
				p["Changeable"] = false
			case "field_read":
				p["Text"] = nil
			case "field_missing":
				h.fields[id] = nil
			case "execute_button":
				h.button["Changeable"] = false
			}
			r := h.run("set_batch_fields", Result{"fields": Result{"wnd[0]/usr/txtP_A": "private", id: "private"}})
			if r["code"] != "FILTER_UNAVAILABLE" || r["filter_reason"] != reason || r["terminal"] != true || r["next_action"] != "stop" || r["partial"] != false || len(r["set"].(Result)) != 0 || h.writes+h.presses != 0 || strings.Contains(r["error"].(string), "private") {
				t.Fatal(r)
			}
		})
	}
}
