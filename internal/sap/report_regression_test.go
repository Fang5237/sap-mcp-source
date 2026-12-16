package sap

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// This harness only models SAP properties and mutations.
type reportHarness struct {
	f               *fakeSAP
	page            Result
	window          string
	button          Result
	fields          map[string]Result
	writes, presses int
	hook            func(string, string, int16)
}

func newReportHarness(t *testing.T) *reportHarness {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	f := fixtureSAP(t)
	f.c.readonly = func() bool { return false }
	if r := f.run("connect_existing", "{}"); r["ok"] != true {
		t.Fatal(r)
	}
	h := &reportHarness{
		f:      f,
		page:   Result{"Transaction": "ZDYNAMIC", "Program": "ZDYNAMIC", "ScreenNumber": 1000},
		window: "wnd[0]",
		button: Result{"Id": f.id.id + "/" + executeReport, "Type": "GuiButton", "Text": "", "Tooltip": "Execute (F8)", "Changeable": true, "IconName": "B_EXEC"},
		fields: map[string]Result{},
	}
	for _, id := range []string{"wnd[0]/usr/txtP_A", "wnd[0]/usr/txtP_B", "wnd[0]/usr/chkP_TEST", "wnd[0]/usr/chkCUSTOM-VALUE", "wnd[0]/usr/txtCUSTOM-VALUE"} {
		typ := "GuiTextField"
		if strings.Contains(id, "/chk") {
			typ = "GuiCheckBox"
		}
		h.fields[id] = Result{"Id": f.id.id + "/" + id, "Type": typ, "Text": "", "Changeable": true, "Selected": false}
	}
	control := func(id string, props Result) node {
		return fake(func(mode int16, key string, values ...any) (any, error) {
			if h.hook != nil {
				h.hook(id, key, mode)
			}
			if key == "Press" {
				h.presses++
				h.page["ScreenNumber"] = 2000
				return nil, nil
			}
			if mode == set {
				h.writes++
				props[key] = values[0]
				return nil, nil
			}
			return props[key], nil
		})
	}
	f.c.binding.sess = fake(func(mode int16, key string, values ...any) (any, error) {
		switch key {
		case "Info":
			return mockProps(h.page), nil
		case "ActiveWindow":
			return mockProps(Result{"Id": f.id.id + "/" + h.window, "Type": "GuiMainWindow", "Text": "dynamic report", "Children": collectionOf()}), nil
		case "FindById":
			id := strings.TrimPrefix(fmt.Sprint(values[0]), f.id.id+"/")
			if id == executeReport {
				if h.button == nil {
					return nil, errors.New("missing execute")
				}
				return control(id, h.button), nil
			}
			if props, ok := h.fields[id]; ok {
				if props == nil {
					return nil, errors.New("missing field")
				}
				return control(id, props), nil
			}
		}
		return f.invoke(mode, key, values...)
	})
	return h
}

func (h *reportHarness) run(name string, values Result) Result {
	raw, err := json.Marshal(values)
	if err != nil {
		panic(err)
	}
	return h.f.c.secure(Request{"sap_" + name, raw})
}

func TestDynamicReportCompatibility(t *testing.T) {
	h := newReportHarness(t)
	if r := h.run("set_field", Result{"field_id": "wnd[0]/usr/txtP_A", "value": "private-value"}); r["matched"] != true || h.writes != 1 || strings.Contains(fmt.Sprint(r), "private-value") {
		t.Fatal(r)
	}
	if _, err := os.Stat(legacyPath()); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestDynamicReportUnknownControls(t *testing.T) {
	for _, scenario := range []string{"selection-checkbox", "selection-field", "ordinary-checkbox", "ordinary-field"} {
		t.Run(scenario, func(t *testing.T) {
			h := newReportHarness(t)
			ordinary := strings.HasPrefix(scenario, "ordinary")
			if ordinary {
				h.page["ScreenNumber"] = 2000
			}
			name, values := "set_field", Result{"field_id": "wnd[0]/usr/txtCUSTOM-VALUE", "value": "test"}
			if strings.HasSuffix(scenario, "checkbox") {
				name, values = "select_checkbox", Result{"checkbox_id": "wnd[0]/usr/chkCUSTOM-VALUE", "selected": true}
			}
			r := h.run(name, values)
			if ordinary {
				if r["ok"] != true || h.writes != 1 {
					t.Fatal(r, h.writes)
				}
			} else if r["code"] != "FILTER_UNAVAILABLE" || h.writes != 0 || r["terminal"] != true {
				t.Fatal(r, h.writes)
			}
		})
	}
}

func TestDynamicReportStopsOnLateChange(t *testing.T) {
	for _, scenario := range []string{"program", "transaction", "popup", "identity", "readonly", "after-write"} {
		t.Run(scenario, func(t *testing.T) {
			h := newReportHarness(t)
			idChecks := 0
			changed := false
			h.hook = func(id, key string, mode int16) {
				if strings.HasPrefix(id, "wnd[0]/usr/txtP_") && key == "Id" {
					idChecks++
				}
				trigger := idChecks == 2 && key == "Id"
				if scenario == "after-write" {
					trigger = mode == set && key == "Text"
				}
				if changed || !trigger {
					return
				}
				changed = true
				switch scenario {
				case "program", "after-write":
					h.page["Program"] = "ZOTHER"
				case "transaction":
					h.page["Transaction"] = "ZOTHER"
				case "popup":
					h.window = "wnd[1]"
				case "identity":
					h.f.id.client = "600"
				case "readonly":
					h.f.c.readonly = func() bool { return true }
				}
			}
			name, values := "set_field", Result{"field_id": "wnd[0]/usr/txtP_A", "value": "private-a"}
			if scenario == "after-write" {
				name, values = "set_batch_fields", Result{"fields": Result{"wnd[0]/usr/txtP_A": "private-a", "wnd[0]/usr/txtP_B": "private-b"}}
			}
			r := h.run(name, values)
			wantWrites := 0
			if scenario == "after-write" {
				wantWrites = 1
				if r["code"] != "QUERY_INTERRUPTED" || r["partial"] != true {
					t.Fatal(r)
				}
			}
			if !changed || r["ok"] == true || r["terminal"] != true || h.writes != wantWrites || h.presses != 0 {
				t.Fatal(r, changed, h.writes, h.presses)
			}
		})
	}
}

func TestDynamicReportReadOnly(t *testing.T) {
	for name, values := range map[string]Result{
		"set_field":           {"field_id": "wnd[0]/usr/txtP_A", "value": "test"},
		"set_batch_fields":    {"fields": Result{"wnd[0]/usr/txtP_A": "test"}},
		"select_checkbox":     {"checkbox_id": "wnd[0]/usr/chkP_TEST", "selected": true},
		"send_key":            {"key": "F8"},
		"press_button":        {"button_id": executeReport},
		"execute_transaction": {"tcode": "ZDYNAMIC"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newReportHarness(t)
			h.f.c.readonly = func() bool { return true }
			r := h.run(name, values)
			if r["code"] != "READ_ONLY" || h.writes != 0 || h.presses != 0 || len(h.f.log) != 0 {
				t.Fatal(r, h.writes, h.presses, h.f.log)
			}
		})
	}
}

func TestDynamicReportExecuteIdentity(t *testing.T) {
	for _, scenario := range []string{"ok", "missing", "save", "wrong-id", "wrong-icon", "wrong-tooltip"} {
		t.Run(scenario, func(t *testing.T) {
			h := newReportHarness(t)
			switch scenario {
			case "missing":
				h.button = nil
			case "save":
				h.button["Text"] = "保存"
			case "wrong-id":
				h.button["Id"] = "/app/con[1]/ses[0]/" + executeReport
			case "wrong-icon":
				h.button["IconName"] = "B_SAVE"
			case "wrong-tooltip":
				h.button["Tooltip"] = "Save(F8)"
			}
			r := h.run("send_key", Result{"key": "F8"})
			if scenario == "ok" {
				if r["ok"] != true || h.presses != 1 || r["screen_number"] != 2000 {
					t.Fatal(r, h.presses)
				}
			} else if r["code"] != "FILTER_UNAVAILABLE" || h.presses != 0 || len(h.f.log) != 0 {
				t.Fatal(r, h.presses, h.f.log)
			}
		})
	}
}

func TestDynamicReportRetainsFilters(t *testing.T) {
	for _, scenario := range []string{"automatic", "disabled", "corrupt", "legacy-button-changed", "late-program-change"} {
		t.Run(scenario, func(t *testing.T) {
			h := newReportHarness(t)
			h.fields["wnd[0]/usr/txtP_A"]["Text"] = "existing-filter"
			wantOK := scenario != "legacy-button-changed" && scenario != "late-program-change"
			if scenario == "corrupt" {
				legacyFixture(t, "[")
			} else if scenario == "disabled" || scenario == "legacy-button-changed" {
				legacyFixture(t, `[{"System":"DEV","Client":"800","Code":"ZDYNAMIC","Disabled":true}]`)
			}
			switch scenario {
			case "legacy-button-changed":
				h.button["IconName"] = "B_SAVE"
			case "late-program-change":
				reads := 0
				h.hook = func(id, key string, mode int16) {
					if id == executeReport && key == "Text" {
						reads++
						if reads == 2 {
							h.page["Program"] = "ZOTHER"
						}
					}
				}
			}
			r := h.run("execute_transaction", Result{"tcode": "/nZDYNAMIC"})
			if (r["ok"] == true) != wantOK || h.writes != 0 || h.presses != 0 || len(h.f.log) != 0 || h.fields["wnd[0]/usr/txtP_A"]["Text"] != "existing-filter" {
				t.Fatal(r, h.writes, h.presses, h.f.log)
			}
		})
	}
}
