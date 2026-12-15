package sap

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestConsentAndPrivacy(t *testing.T) {
	f := fixtureSAP(t)
	ro := false
	f.c.readonly = func() bool { return ro }
	calls := 0
	f.c.confirm = func(string) bool { calls++; return false }
	run := func(n, s string) Result { return f.c.secure(Request{"sap_" + n, json.RawMessage(s)}) }
	for _, n := range []string{"list_connections", "connect_existing", "get_session_info", "get_screen_info"} {
		r := run(n, "{}")
		if r["ok"] != true || strings.Contains(fmt.Sprint(r), "DEMO") || r["message"] != nil || r["title"] != nil {
			t.Fatal(n, r)
		}
	}
	f.values["F"] = "private"
	if run("read_field", `{"field_id":"F"}`)["value"] != nil {
		t.Fatal("raw field")
	}
	detail := `{"field_id":"F","include_details":true}`
	if run("read_field", detail)["code"] != "CONSENT_DENIED" {
		t.Fatal("detail denied")
	}
	if run("send_key", `{"key":"SAVE","approved":true}`)["code"] != "INVALID_ARGUMENT" {
		t.Fatal("unexpected approval flag")
	}
	for _, test := range []struct{ n, a string }{{"connect", `{"system_description":"X"}`}, {"send_key", `{"key":"SAVE"}`}, {"set_field", `{"field_id":"F","value":"V"}`}, {"press_button", `{"button_id":"B"}`}, {"execute_transaction", `{"tcode":"Z"}`}, {"select_checkbox", `{"checkbox_id":"C"}`}} {
		ro = true
		if r := run(test.n, test.a); r["code"] != "READ_ONLY" {
			t.Fatal(test, r)
		}
		ro = false
		if r := run(test.n, test.a); r["code"] != "CONSENT_DENIED" {
			t.Fatal(test, r)
		}
	}
	if len(f.log) > 0 || calls != 7 {
		t.Fatal(calls, f.log)
	}
	f.c.confirm = func(string) bool { f.modal = true; return true }
	if r := run("press_button", `{"button_id":"B"}`); r["code"] != "SCREEN_CHANGED" || len(f.log) > 0 {
		t.Fatal(r)
	}
	f.modal = false
	calls = 0
	f.c.confirm = func(string) bool { calls++; return calls == 1 }
	if r := run("set_batch_fields", `{"fields":{"A":"1","B":"2"}}`); r["partial"] != true || len(f.log) != 1 {
		t.Fatal(r)
	}
	calls = 0
	if run("read_field", detail)["value"] != "private" || run("read_field", detail)["value"] != nil {
		t.Fatal("single-use consent")
	}
}

func TestLocalButtonConsent(t *testing.T) {
	f := fixtureSAP(t)
	f.c.readonly = func() bool { return false }
	if r := f.run("connect_existing", "{}"); r["ok"] != true {
		t.Fatal(r)
	}
	click := func() Result { return f.c.secure(Request{"sap_press_button", json.RawMessage(`{"button_id":"B"}`)}) }
	for _, label := range []string{"保存", "提交", "过账"} {
		f.values["button.Text"] = label + "-local-only"
		f.values["button.Tooltip"] = "private-tip"
		asked := 0
		f.c.confirm = func(body string) bool {
			asked++
			if !strings.Contains(body, label+"-local-only") || !strings.Contains(body, "private-tip") {
				t.Fatal(body)
			}
			return asked == 1
		}
		f.log = nil
		for i := 0; i < 2; i++ {
			r := click()
			if i == 0 && r["ok"] != true || i == 1 && r["code"] != "CONSENT_DENIED" || strings.Contains(fmt.Sprint(r), "local-only") || strings.Contains(fmt.Sprint(r), "private-tip") {
				t.Fatal(r)
			}
		}
		if asked != 2 || strings.Join(f.log, ",") != "B/Press" {
			t.Fatal(asked, f.log)
		}
	}
	for _, key := range []string{"Text", "Tooltip", "Id", "Type"} {
		f.log = nil
		f.c.confirm = func(string) bool { f.values["button."+key] = "changed"; return true }
		if r := click(); r["code"] != "SCREEN_CHANGED" || len(f.log) != 0 {
			t.Fatal(key, r, f.log)
		}
		delete(f.values, "button."+key)
	}
	f.c.confirm = func(body string) bool {
		if !strings.Contains(body, "无法读取按钮文字") {
			t.Fatal(body)
		}
		return false
	}
	if r := click(); r["code"] != "CONSENT_DENIED" {
		t.Fatal(r)
	}
	f.c.confirm = func(string) bool { t.Fatal("unexpected consent"); return true }
	f.values["button.Type"] = "GuiPasswordField"
	if r := click(); r["code"] != "INVALID_ARGUMENT" || len(f.log) > 0 {
		t.Fatal(r, f.log)
	}
}

func TestBusinessConsentInvalidated(t *testing.T) {
	for _, req := range []Request{
		{"sap_press_button", json.RawMessage(`{"button_id":"B"}`)},
		{"sap_send_key", json.RawMessage(`{"key":"Ctrl S"}`)},
	} {
		t.Run(req.Name, func(t *testing.T) {
			f := fixtureSAP(t)
			locked := false
			f.c.readonly = func() bool { return locked }
			if r := f.run("connect_existing", "{}"); r["ok"] != true {
				t.Fatal(r)
			}
			f.values["button.Tooltip"] = "private-tip"
			for _, code := range []string{"SCREEN_CHANGED", "READ_ONLY"} {
				f.modal = false
				asked := 0
				f.c.confirm = func(body string) bool {
					asked++
					if req.Name == "sap_press_button" {
						if !strings.Contains(body, "无法读取按钮文字") || !strings.Contains(body, "private-tip") {
							t.Fatal(body)
						}
					} else if !strings.Contains(body, "VKey 11，通常为保存") {
						t.Fatal(body)
					}
					f.modal = code == "SCREEN_CHANGED"
					locked = code == "READ_ONLY"
					return true
				}
				r := f.c.secure(req)
				if asked != 1 || r["code"] != code || len(f.log) != 0 || strings.Contains(fmt.Sprint(r), "private-tip") {
					t.Fatal(asked, r, f.log)
				}
			}
		})
	}
}

func TestSaveKeyConsent(t *testing.T) {
	f := fixtureSAP(t)
	f.c.readonly = func() bool { return false }
	if r := f.run("connect_existing", "{}"); r["ok"] != true {
		t.Fatal(r)
	}
	calls := 0
	f.c.confirm = func(body string) bool {
		calls++
		if !strings.Contains(body, "VKey 11，通常为保存") {
			t.Fatal(body)
		}
		return calls == 1
	}
	for i, k := range []string{"SAVE", "Ctrl+S", "CTRL_S", "F11", "011", "11"} {
		r := f.c.secure(Request{"sap_send_key", json.RawMessage(fmt.Sprintf(`{"key":%q}`, k))})
		if i == 0 && r["ok"] != true || i > 0 && r["code"] != "CONSENT_DENIED" || calls != i+1 || len(f.log) != 1 {
			t.Fatal(k, r, calls, f.log)
		}
	}
}
