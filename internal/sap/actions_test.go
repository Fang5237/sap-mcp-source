package sap

import (
	"encoding/json"
	"fmt"
	ole "github.com/go-ole/go-ole"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestContract(t *testing.T) {
	required := strings.Fields("health_check list_instances list_connections connect connect_existing disconnect get_session_info get_screen_info execute_transaction send_key read_field set_field set_batch_fields press_button select_checkbox read_table")
	if len(legacyTools()) != len(required) {
		t.Fatal("tool count")
	}
	for i, s := range legacyTools() {
		if s.Name != "sap_"+required[i] {
			t.Fatalf("tool changed: %s", s.Name)
		}
		if _, e := json.Marshal(s.Schema); e != nil {
			t.Fatal(e)
		}
	}
	for _, bad := range []Request{
		{"sap_read_table", json.RawMessage(`{"table_id":"id","max_rows":-1}`)},
		{"sap_connect_existing", json.RawMessage("{\"session_index\":-1}")},
		{"sap_connect_existing", json.RawMessage("{\"session_index\":2147483648}")},
		{"sap_connect_existing", json.RawMessage("{\"session_index\":1.2}")},
		{"sap_send_key", json.RawMessage("{}")},
		{"sap_set_batch_fields", json.RawMessage("{\"fields\":{\"x\":\"1\",\"x\":\"2\"}}")},
		{"sap_read_table", json.RawMessage("{\"table_id\":\"a\",\"columns\":[null]}")},
		{"sap_get_screen_info", json.RawMessage("{\"unknown\":\"abc\"}")},
		{"sap_set_field", json.RawMessage("{\"value\":\"s\",\"field_id\":\"\"}")},
	} {
		if _, e := parse(bad); e == nil {
			t.Fatalf("should reject %s", bad.Args)
		}
	}
	a, e := parse(Request{"sap_read_table", json.RawMessage("{\"table_id\":\"id\"}")})
	if e != nil || a.i("max_rows") != 1000 || a.columnsOnly || !a.selected || a.s("window") != "wnd[0]" {
		t.Fatal("defaults")
	}
}
func TestVirtualKeys(t *testing.T) {
	for k, want := range map[string]int{"BACK": 3, "ENTER": 0, "F8": 8, "CTRL_S": 11, "F11": 11, "ESC": 12, "SHIFT+F1": 13, "shift+F10": 94, "CTRL+F1": 25, "CTRL_SHIFT_F10": 46, "Ctrl+Shift+F12": 48, "094": 94} {
		if got, e := keyCode(k); e != nil || got != want {
			t.Fatal(k, got, e)
		}
	}
	if _, e := keyCode("Resend"); e == nil {
		t.Fatal("unknown key")
	}
}

type fakeSAP struct {
	c               *controller
	id              identity
	app, conn, sess node
	values          Result
	log             []string
	login           bool
	busy, modal     bool
	fail            string
}

func (f *fakeSAP) invoke(m int16, k string, args ...any) (any, error) {
	switch k {
	case "Info":
		return mockProps(Result{"SystemName": f.id.system, "Client": f.id.client, "User": f.id.user, "SessionNumber": 1, "SystemNumber": "01", "Language": "ZH", "Transaction": "SESSION_MANAGER", "ScreenNumber": "0100", "Program": "SAPLSMTR_NAVIGATION"}), nil
	case "Busy":
		return f.busy, nil
	case "Id":
		return f.id.id, nil
	case "ActiveWindow":
		win := "wnd[0]"
		if f.modal {
			win = "wnd[1]"
		}
		return mockProps(Result{"Id": f.id.id + "/" + win, "Text": "中文窗口"}), nil
	case "FindById":
		id := args[0].(string)
		if strings.HasSuffix(id, "sbar") {
			return mockProps(Result{"MessageType": "S", "Text": "正常", "MessageId": "01", "MessageNumber": "32"}), nil
		}
		return fake(func(mode int16, key string, params ...any) (any, error) {
			if id == "B" && mode == get {
				if v, ok := f.values["button."+key]; ok {
					return v, nil
				}
				switch key {
				case "Type":
					return "GuiButton", nil
				case "Id":
					return "wnd[0]/B", nil
				}
			}
			if key == "Type" {
				if id == "password" {
					return "GuiPasswordField", nil
				}
				return "GuiTextField", nil
			}
			if mode == get {
				return f.values[id], nil
			}
			f.log = append(f.log, id+"/"+key)
			if id == f.fail {
				return nil, ole.NewErrorWithDescription(0x8001010A, "sensitive-value")
			}
			if mode == set {
				f.values[id] = params[0]
			}
			if key == "SendVKey" && f.login {
				f.id.user = "DEMO"
			}
			return nil, nil
		}), nil
	case "StartTransaction":
		f.log = append(f.log, fmt.Sprint(args[0]))
		if f.fail != "" {
			return nil, ole.NewError(0x8001010A)
		}
		return nil, nil
	}
	return nil, ole.NewError(0x80020003)
}
func fixtureSAP(t *testing.T) *fakeSAP {
	f := &fakeSAP{id: identity{fmt.Sprintf("test-%d-%d", os.Getpid(), time.Now().UnixNano()), "/app/con[0]/ses[0]", "ZZZ", "800", "DEMO", "test"}, values: Result{}}
	f.sess = fake(f.invoke)
	f.conn = fake(func(m int16, k string, a ...any) (any, error) {
		if k == "CloseSession" {
			f.log = append(f.log, "close")
			return nil, nil
		}
		if k == "Description" {
			return "Sandbox", nil
		}
		return collectionOf(f.sess), nil
	})
	f.app = fake(func(m int16, k string, a ...any) (any, error) {
		if k == "OpenConnection" {
			f.log = append(f.log, "open")
			return f.conn, nil
		}
		return collectionOf(f.conn), nil
	})
	f.c = &controller{apps: func() ([]node, error) { return []node{f.app}, nil }, identify: func(node) (identity, error) { return f.id, nil },
		lookup: func(a args) (login, error) { return login{"800", "DEMO", "sensitive-value", "ZH"}, nil }}
	t.Cleanup(f.c.drop)
	return f
}
func (f *fakeSAP) run(k string, a string) Result {
	return f.c.execute(Request{"sap_" + k, json.RawMessage(a)})
}
func TestBindingAndActions(t *testing.T) {
	f := fixtureSAP(t)
	if r := f.run("connect_existing", "{}"); r["ok"] != true {
		t.Fatal(r)
	}
	if r := f.run("get_screen_info", "{}"); r["message"] != "正常" || r["active_window"] != "wnd[0]" {
		t.Fatal(r)
	}
	f.modal = true
	if r := f.run("get_screen_info", "{}"); r["active_window"] != "wnd[1]" {
		t.Fatal(r)
	}
	if r := f.run("set_field", "{\"field_id\":\"MATNR\",\"value\":\"00001\"}"); r["ok"] != true {
		t.Fatal(r)
	}
	if r := f.run("read_field", "{\"field_id\":\"MATNR\"}"); r["value"] != "00001" {
		t.Fatal(r)
	}
	if r := f.run("read_field", "{\"field_id\":\"password\"}"); r["code"] != "SENSITIVE_FIELD" {
		t.Fatal(r)
	}
	if r := f.run("select_checkbox", "{\"checkbox_id\":\"id\",\"selected\":false}"); r["selected"] != false || f.values["id"] != false {
		t.Fatal(r)
	}
	if r := f.run("press_button", "{\"button_id\":\"btn\"}"); r["code"] != "CONSENT_DENIED" {
		t.Fatal(r)
	}
	if r := f.run("execute_transaction", "{\"tcode\":\"/nMM03\"}"); r["ok"] != true || f.log[len(f.log)-1] != "MM03" {
		t.Fatal(r)
	}
	if r := f.run("send_key", "{\"key\":\"CTRL+F1\"}"); r["ok"] != true {
		t.Fatal(r)
	}
	if r := f.run("disconnect", "{}"); r["closed"] != false || taken(f.id.window) {
		t.Fatal(r)
	}
}
func TestLoginAndOwnership(t *testing.T) {
	f := fixtureSAP(t)
	f.id.user = ""
	f.login = true
	r := f.run("connect", "{\"system_description\":\"demo\"}")
	if r["ok"] != true || r["user"] != "DEMO" || len(f.log) != 6 {
		t.Fatal(r, f.log)
	}
	if r = f.run("disconnect", "{}"); r["closed"] != true || f.log[len(f.log)-1] != "close" {
		t.Fatal(r)
	}
	f.id.user = ""
	f.login = false
	if r = f.run("connect", "{\"system_description\":\"demo\"}"); r["code"] != "LOGIN_REQUIRED" || f.c.binding != nil {
		t.Fatal(r)
	}
	f.login = true
	f.modal = true
	if r = f.run("connect", "{\"system_description\":\"demo\"}"); r["code"] != "LOGIN_DIALOG" {
		t.Fatal(r)
	}
	if strings.Contains(fmt.Sprint(r), "sensitive-value") {
		t.Fatal("leak")
	}
}
func TestOrderedBatchAndNoWriteReplay(t *testing.T) {
	f := fixtureSAP(t)
	f.run("connect_existing", "{}")
	f.fail = "B"
	r := f.run("set_batch_fields", "{\"fields\":{\"Z\":\"中文\",\"B\":\"sensitive-value\",\"A\":\"x\"}}")
	if r["ok"] != false || r["partial"] != true || r["failed_field"] != "B" || len(f.log) != 2 || f.log[0] != "Z/Text" || strings.Contains(fmt.Sprint(r), "sensitive-value") {
		t.Fatal(r, f.log)
	}
	if r = f.run("execute_transaction", "{\"tcode\":\"ZZZ\"}"); r["ok"] != false || len(f.log) != 3 {
		t.Fatal("transaction replayed")
	}
	f.c.readonly = func() bool { return false }
	f.c.confirm = func(string) bool { return true }
	if r = f.c.secure(Request{"sap_press_button", json.RawMessage(`{"button_id":"B"}`)}); r["ok"] != false || len(f.log) != 4 {
		t.Fatal("button replayed")
	}
}
func TestRecoveryAndLease(t *testing.T) {
	f := fixtureSAP(t)
	f.run("connect_existing", "{}")
	if !taken(f.id.window) {
		t.Fatal("missing lease")
	}
	l, e := claim(f.id.window)
	if e == nil {
		l.close()
		t.Fatal("double lease")
	}
	dead := fake(func(int16, string, ...any) (any, error) { return nil, ole.NewError(0x80010108) })
	f.c.binding.sess = dead
	if r := f.run("get_session_info", "{}"); r["user"] != "DEMO" {
		t.Fatal("same session recovery", r)
	}
	f.c.binding.sess = dead
	f.id.session = "different"
	if r := f.run("get_session_info", "{}"); r["code"] != "SESSION_LOST" || taken(f.id.window) {
		t.Fatal(r)
	}
	f.run("connect_existing", "{}")
	f.id.user = "SOMEONE"
	if r := f.run("press_button", "{\"button_id\":\"x\"}"); r["code"] != "SESSION_CHANGED" || len(f.log) != 0 {
		t.Fatal(r)
	}
}
func TestCredentials(t *testing.T) {
	file := filepath.Join(t.TempDir(), "测试.env")
	os.WriteFile(file, []byte("SAP_LANGUAGE=ZH\nSAP_USER=FAKE\nSAP_PASSWORD=not-a-password\n"), 0600)
	t.Setenv("SAP_ENV_FILE", file)
	t.Setenv("SAP_USER", "FAKE_ENV")
	t.Setenv("SAP_CLIENT", "123")
	t.Setenv("SAP_LANGUAGE", "EN")
	t.Setenv("SAP_PASSWORD", "fake-env-value")
	a, _ := parse(Request{"sap_connect", json.RawMessage("{\"system_description\":\"unit-test-only\",\"client\":\"000\"}")})
	l, e := credentials(a)
	if e != nil || l.user != "FAKE_ENV" || l.client != "000" || l.password != "fake-env-value" {
		t.Fatal("credentials")
	}
	a.strings["password"] = "fake-arg"
	if l, e = credentials(a); e != nil || l.password != "fake-arg" {
		t.Fatal("explicit password")
	}
}
