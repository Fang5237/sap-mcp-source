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
