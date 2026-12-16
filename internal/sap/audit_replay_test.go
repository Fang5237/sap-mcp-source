package sap

import (
	"encoding/json"
	"fmt"
	ole "github.com/go-ole/go-ole"
	"os"
	"strings"
	"testing"
)

// This fixture preserves only tool names, result codes and old prompt counts.
// Requests below are synthetic. No field values, account identities or captions
// from the desktop log are retained or replayed.
func TestWorkBuddyAuditReplay(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	raw, err := os.ReadFile("testdata/tool-replay.json")
	if err != nil {
		t.Fatal(err)
	}
	var events []struct {
		Tool               string
		OK                 bool
		Code               string
		Approved, Rejected int
	}
	if err = json.Unmarshal(raw, &events); err != nil {
		t.Fatal(err)
	}
	if len(events) != 45 {
		t.Fatal(len(events))
	}
	f := fixtureSAP(t)
	f.c.readonly = func() bool { return false }
	base := f.sess
	syntheticFailure := false
	f.sess = fake(func(m int16, k string, a ...any) (any, error) {
		if k == "FindById" && a[0] == "F" && syntheticFailure {
			original, err := base.invoke(m, k, a...)
			if err != nil {
				return nil, err
			}
			target := original.(node)
			return fake(func(mode int16, key string, p ...any) (any, error) {
				if mode == set {
					return nil, ole.NewError(0x80004005)
				}
				return target.invoke(mode, key, p...)
			}), nil
		}
		if k == "FindById" && (a[0] == "wnd[0]" || a[0] == "wnd[0]/usr") {
			id := a[0].(string)
			return fake(func(mode int16, key string, p ...any) (any, error) {
				switch key {
				case "Type":
					return "GuiUserArea", nil
				case "Id":
					return f.id.id + "/" + id, nil
				case "Children":
					return collectionOf(), nil
				case "SendVKey":
					f.log = append(f.log, "mock-key")
					return nil, nil
				}
				return "", nil
			}), nil
		}
		return base.invoke(m, k, a...)
	})
	f.values["F"] = "synthetic-value"
	approved, rejected := 0, 0
	for i, event := range events {
		approved += event.Approved
		rejected += event.Rejected
		v := Result{}
		switch event.Tool {
		case "sap_find_control":
			v["query"] = "F"
		case "sap_run_query_template":
			v["template_id"] = "selection_overview"
		case "sap_read_fields":
			ids := []string{"F"}
			if event.Code == "FIELD_LIMIT" {
				for len(ids) < 21 {
					ids = append(ids, fmt.Sprint("F", len(ids)))
				}
			}
			v["field_ids"] = ids
		case "sap_set_field":
			v = Result{"field_id": "F", "value": "synthetic-value"}
		case "sap_set_batch_fields":
			v = Result{"fields": Result{"A": "first", "F": "synthetic-value"}}
		case "sap_send_key":
			v["key"] = "ENTER"
		case "sap_press_button":
			v["button_id"] = "B"
		case "sap_check_query_fields":
			v["fields"] = Result{"wnd[0]/usr/txtP_UNKNOWN": "expected"}
		}
		syntheticFailure = event.Code == "COM_ERROR"
		payload, _ := json.Marshal(v)
		r := f.c.secure(Request{event.Tool, payload})
		expected := event.Code
		// A rejected call never reaches the MCP server. These historical rows model
		// a new dispatch after permission was granted in the client.
		if expected == "CONSENT_DENIED" {
			expected = ""
		}
		if expected != "" {
			if r["code"] != expected || r["terminal"] != true || r["next_action"] != "stop" {
				t.Fatalf("event %d %s: %v", i+1, event.Tool, r)
			}
		} else if r["ok"] != true {
			t.Fatalf("event %d %s: %v", i+1, event.Tool, r)
		}
		if r["code"] == "CONSENT_DENIED" {
			t.Fatal("server requested a second permission decision")
		}
	}
	if approved != 29 || rejected != 2 {
		t.Fatal(approved, rejected)
	}
	t.Logf("replayed %d synthetic requests; desktop baseline had %d approvals and %d rejections", len(events), approved, rejected)
}

func TestClientAuthorizationAudit(t *testing.T) {
	event := auditEvent{Tool: "sap_set_batch_fields", OK: true, AuthorizationSource: "client"}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	var out Result
	if json.Unmarshal(raw, &out) != nil || out["authorization_source"] != "client" || out["approved"] != float64(0) || out["rejected"] != float64(0) {
		t.Fatal(string(raw))
	}
	for _, spec := range Tools() {
		text := spec.Description + fmt.Sprint(spec.Schema)
		for _, old := range []string{"免确认", "逐次确认", "本机确认", "本地确认", "明确授权", "每次授权", "助手确认弹窗"} {
			if strings.Contains(text, old) {
				t.Fatal(spec.Name, old)
			}
		}
	}
}
