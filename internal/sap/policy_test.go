package sap

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestClientAuthorizationAndPrivacy(t *testing.T) {
	f := fixtureSAP(t)
	ro := false
	f.c.readonly = func() bool { return ro }
	run := func(n, s string) Result { return f.c.secure(Request{"sap_" + n, json.RawMessage(s)}) }
	for _, n := range []string{"list_connections", "connect_existing", "get_session_info", "get_screen_info"} {
		r := run(n, "{}")
		if r["ok"] != true || strings.Contains(fmt.Sprint(r), "DEMO") || r["title"] != nil {
			t.Fatal(n, r)
		}
	}
	f.values["F"] = "private"
	if run("read_field", `{"field_id":"F"}`)["value"] != nil {
		t.Fatal("raw field")
	}
	if r := run("read_field", `{"field_id":"F","include_details":true}`); r["value"] != "private" {
		t.Fatal(r)
	}
	if run("send_key", `{"key":"SAVE","approved":true}`)["code"] != "INVALID_ARGUMENT" {
		t.Fatal("model approval flag")
	}
	for _, tc := range []struct{ n, a string }{
		{"connect", `{"system_description":"X"}`}, {"send_key", `{"key":"SAVE"}`}, {"set_field", `{"field_id":"F","value":"V"}`}, {"press_button", `{"button_id":"B"}`}, {"execute_transaction", `{"tcode":"Z"}`}, {"select_checkbox", `{"checkbox_id":"C"}`},
	} {
		ro = true
		r := run(tc.n, tc.a)
		if r["code"] != "READ_ONLY" || r["terminal"] != true || r["next_action"] != "stop" {
			t.Fatal(tc, r)
		}
	}
	if len(f.log) != 0 {
		t.Fatal(f.log)
	}
	ro = false
	if r := run("set_batch_fields", `{"fields":{"A":"1","B":"2"}}`); r["ok"] != true || len(f.log) != 2 {
		t.Fatal(r, f.log)
	}
	f.fail = "D"
	if r := run("set_batch_fields", `{"fields":{"C":"1","D":"sensitive-value","E":"3"}}`); r["ok"] != false || r["partial"] != true || r["failed_field"] != "D" || r["terminal"] != true || f.values["E"] != nil || strings.Contains(fmt.Sprint(r), "sensitive-value") {
		t.Fatal(r)
	}
}

func TestLocalButtonSnapshot(t *testing.T) {
	f := fixtureSAP(t)
	f.c.readonly = func() bool { return false }
	f.run("connect_existing", "{}")
	click := func() Result { return f.c.secure(Request{"sap_press_button", json.RawMessage(`{"button_id":"B"}`)}) }
	for _, label := range []string{"保存", "提交", "过账"} {
		f.values["button.Text"] = label + "-local-only"
		f.values["button.Tooltip"] = "private-tip"
		f.log = nil
		for i := 0; i < 2; i++ {
			r := click()
			if r["ok"] != true || strings.Contains(fmt.Sprint(r), "local-only") || strings.Contains(fmt.Sprint(r), "private-tip") {
				t.Fatal(r)
			}
		}
		if strings.Join(f.log, ",") != "B/Press,B/Press" {
			t.Fatal(f.log)
		}
	}
	base := f.c.binding.sess
	for _, key := range []string{"Text", "Tooltip", "Id", "Type"} {
		f.log = nil
		finds := 0
		f.c.binding.sess = fake(func(m int16, k string, a ...any) (any, error) {
			if k == "FindById" && a[0] == "B" {
				finds++
				if finds == 2 {
					f.values["button."+key] = "changed"
				}
			}
			return base.invoke(m, k, a...)
		})
		if r := click(); r["code"] != "SCREEN_CHANGED" || len(f.log) != 0 || r["terminal"] != true {
			t.Fatal(key, r, f.log)
		}
		delete(f.values, "button."+key)
	}
	f.c.binding.sess = base
	f.values["button.Type"] = "GuiPasswordField"
	f.log = nil
	if r := click(); r["code"] != "INVALID_ARGUMENT" || len(f.log) != 0 {
		t.Fatal(r, f.log)
	}
}

func TestBusinessStateInvalidated(t *testing.T) {
	for _, kind := range []string{"screen", "mode", "session"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureSAP(t)
			locked := false
			f.c.readonly = func() bool { return locked }
			f.run("connect_existing", "{}")
			base := f.c.binding.sess
			reads := 0
			f.c.binding.sess = fake(func(m int16, k string, a ...any) (any, error) {
				if k == "Info" {
					reads++
					if reads == 2 {
						switch kind {
						case "screen":
							f.modal = true
						case "mode":
							locked = true
						case "session":
							f.id.session = "changed"
						}
					}
				}
				return base.invoke(m, k, a...)
			})
			r := f.c.secure(Request{"sap_send_key", json.RawMessage(`{"key":"SAVE"}`)})
			if r["ok"] == true || r["terminal"] != true || len(f.log) != 0 {
				t.Fatal(kind, r, f.log)
			}
		})
	}
}

func TestSaveKeyClientDispatch(t *testing.T) {
	f := fixtureSAP(t)
	f.c.readonly = func() bool { return false }
	f.run("connect_existing", "{}")
	for i, k := range []string{"SAVE", "Ctrl+S", "CTRL_S", "F11", "011", "11"} {
		r := f.c.secure(Request{"sap_send_key", json.RawMessage(fmt.Sprintf(`{"key":%q}`, k))})
		if r["ok"] != true || len(f.log) != i+1 {
			t.Fatal(k, r, f.log)
		}
	}
}

func TestReadFieldsLongSelectionAndSensitive(t *testing.T) {
	f := fixtureSAP(t)
	f.c.readonly = func() bool { return false }
	f.run("connect_existing", "{}")
	ids := []string{}
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("wnd[0]/usr/%s%d", strings.Repeat("x", 60), i)
		ids = append(ids, id)
		f.values[id] = "value"
	}
	raw, _ := json.Marshal(Result{"field_ids": ids})
	if r := f.c.secure(Request{"sap_read_fields", raw}); r["ok"] != true || len(r["values"].(Result)) != 20 {
		t.Fatal(r)
	}
	raw, _ = json.Marshal(Result{"field_ids": []string{ids[0], "password"}})
	if r := f.c.secure(Request{"sap_read_fields", raw}); r["code"] != "SENSITIVE_FIELD" || r["values"] != nil || r["terminal"] != true {
		t.Fatal(r)
	}
}
