package sap

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestProcessLease(t *testing.T) {
	if key := os.Getenv("SAP_TEST_CLAIM"); key != "" {
		l, e := claim(key)
		if os.Getenv("SAP_TEST_BUSY") == "yes" {
			if e == nil || failure(e)["code"] != "SESSION_IN_USE" {
				t.Fatal(e)
			}
		} else if e != nil || l == nil {
			t.Fatal(e)
		}
		return
	}
	key := fmt.Sprintf("test.cross.%d", os.Getpid())
	l, e := claim(key)
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	for _, mode := range []string{"yes", "no", "no"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestProcessLease$")
		cmd.Env = append(os.Environ(), "SAP_TEST_CLAIM="+key, "SAP_TEST_BUSY="+mode)
		if data, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(data))
		}
		l.close()
	}
}
func TestInteractiveTools(t *testing.T) {
	if len(Tools()) != 45 || len(ToolsForMode(true)) != 24 {
		t.Fatal("inventory")
	}
	for _, spec := range interactions() {
		t.Run(spec.Name, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			f := fixtureSAP(t)
			c := f.c
			ro := false
			c.readonly = func() bool { return ro }
			if f.run("connect_existing", "{}")["ok"] != true {
				t.Fatal("connect")
			}
			n := strings.TrimPrefix(spec.Name, "sap_")
			modal := n == "handle_dialog" || n == "select_layout" || n == "set_multi_selection"
			f.modal = modal
			win := "wnd[0]"
			if modal {
				win = "wnd[1]"
			}
			id := win + "/usr/test"
			full := f.id.id + "/" + id
			kind := map[string]string{"select_dropdown": "GuiComboBox", "select_radio": "GuiRadioButton", "select_tab": "GuiTab", "handle_dialog": "GuiButton", "select_menu": "GuiMenu", "navigate_tree": "GuiTree", "set_multi_selection": "GuiTableControl"}[n]
			if kind == "" {
				kind = "GuiGridView"
			}
			args := Result{"control_id": id}
			switch n {
			case "wait_for_screen":
				args = Result{"window": "wnd[0]", "transaction": "SESSION_MANAGER", "screen_number": 100, "wait_seconds": 0}
			case "inspect_context":
				args = Result{}
			case "handle_dialog":
				args["label"] = "OK"
				args["title"] = "中文窗口"
			case "select_dropdown":
				args["option_key"] = "private"
			case "navigate_tree":
				args["node_key"] = "  private"
			case "select_table_rows":
				args["rows"] = []string{"0", "1"}
			case "set_multi_selection":
				args["values"] = []string{"private", "001"}
				args["column_index"] = 1
			case "select_layout":
				args["title"] = "中文窗口"
				args["column"] = "K"
				args["layout"] = "private"
				args["table_id"] = "wnd[0]/usr/result"
				args["expected_columns"] = []string{"K"}
			case "open_table_cell", "select_menu":
				args["target_window"] = "wnd[1]"
				args["target_program"] = "SAPLSMTR_NAVIGATION"
				args["target_screen"] = 100
				if n == "select_menu" {
					args["label"] = "OK"
				} else {
					args["row"] = 0
					args["column"] = "K"
				}
			case "sort_table":
				args["direction"] = "asc"
				args["column"] = "K"
			case "filter_table":
				args["filter_value"] = "private"
				args["column"] = "K"
				args["title"] = "中文窗口"
				args["input_id"] = "wnd[1]/usr/ctxtK-LOW"
			}
			wrong, broken := false, false
			effects := 0
			props := Result{"Id": full, "Type": kind, "Text": "OK", "Selected": false, "Key": "", "SelectedNode": "", "SelectedRows": "", "VisibleRowCount": 2, "RowCount": 2, "ColumnCount": 1, "ColumnOrder": collectionOf("K"), "Parent": mockProps(Result{"SelectedTab": mockProps(Result{"Id": full})})}
			if kind == "GuiGridView" || kind == "GuiTree" {
				props["Type"], props["SubType"] = "GuiShell", strings.TrimPrefix(kind, "Gui")
			}
			cells := []Result{{"Type": "GuiCTextField", "Id": full + "/ctxtRSCSEL_255-SLOW_I[1,0]", "Text": ""}, {"Type": "GuiCTextField", "Id": full + "/ctxtRSCSEL_255-SLOW_I[1,1]", "Text": ""}}
			x := fake(func(m int16, k string, p ...any) (any, error) {
				if k == "Id" && wrong {
					return "foreign", nil
				}
				if m == set || m == call && !strings.HasPrefix(k, "Get") && k != "IsColumnFiltered" {
					effects++
					if broken {
						return nil, errors.New("failed")
					}
				}
				switch k {
				case "Select":
					props["Selected"] = true
					if n == "select_menu" {
						f.modal = true
					}
					return nil, nil
				case "SelectNode":
					props["SelectedNode"] = p[0]
					return nil, nil
				case "Press":
					f.modal = false
					return nil, nil
				case "GetCell":
					return mockProps(cells[p[0].(int)]), nil
				case "SetCurrentCell":
					props["CurrentCellRow"] = p[0]
					props["CurrentCellColumn"] = p[1]
					return nil, nil
				case "DoubleClickCurrentCell":
					f.modal = !modal
					return nil, nil
				case "GetCellValue":
					if n == "select_layout" && p[0] == 1 {
						return "other", nil
					}
					return "private", nil
				case "IsColumnFiltered":
					return true, nil
				case "GetColumnSortType":
					return "Ascending", nil
				case "PressToolbarButton":
					if n == "filter_table" {
						f.modal = true
					}
					return nil, nil
				case "ClearSelection", "SelectColumn", "SelectionChanged":
					return nil, nil
				}
				return mockProps(props).invoke(m, k, p...)
			})
			c.binding.sess = fake(func(m int16, k string, p ...any) (any, error) {
				if k == "ActiveWindow" && wrong && spec.ReadOnly {
					return mockProps(Result{"Id": "wrong"}), nil
				}
				if k == "ActiveWindow" {
					w, typ := "wnd[0]", "GuiMainWindow"
					if f.modal {
						w, typ = "wnd[1]", "GuiModalWindow"
					}
					return mockProps(Result{"Id": f.id.id + "/" + w, "Text": "中文窗口", "Type": typ}), nil
				}
				if k == "FindById" {
					path := p[0].(string)
					switch path {
					case id:
						return x, nil
					case "wnd[0]/usr/result":
						return mockProps(Result{"Id": f.id.id + "/" + path, "Type": "GuiShell", "SubType": "GridView", "ColumnCount": 1, "ColumnOrder": collectionOf("K")}), nil
					case "wnd[1]/usr/ctxtK-LOW":
						return mockProps(Result{"Id": f.id.id + "/" + path, "Type": "GuiCTextField", "Text": ""}), nil
					case "wnd[1]/tbar[0]/btn[0]":
						return fake(func(m int16, k string, p ...any) (any, error) {
							if k == "Press" {
								f.modal = false
								return nil, nil
							}
							return mockProps(Result{"Id": f.id.id + "/" + path, "Type": "GuiButton", "IconName": "B_OKAY"}).invoke(m, k, p...)
						}), nil
					}
				}
				return f.invoke(m, k, p...)
			})
			run := func() Result { raw, _ := json.Marshal(args); return c.secure(Request{spec.Name, raw}) }
			wrong = true
			if r := run(); r["terminal"] != true || effects != 0 {
				t.Fatal("identity", r, effects)
			}
			wrong = false
			// Invalid targets must stop before changing selection or opening a dialog.
			rejectTarget := func(key string, value any, code string) {
				t.Helper()
				old := args[key]
				args[key] = value
				r := run()
				args[key] = old
				if r["code"] != code || r["terminal"] != true || r["next_action"] != "stop" || effects != 0 {
					t.Fatal(n, key, r, effects)
				}
			}
			switch n {
			case "select_table_rows":
				rejectTarget("rows", []string{"0", "2"}, "GRID_UNAVAILABLE")
			case "open_table_cell", "sort_table", "filter_table", "select_layout":
				rejectTarget("column", "MISSING", "GRID_UNAVAILABLE")
				if n == "open_table_cell" {
					rejectTarget("row", 2, "GRID_UNAVAILABLE")
				}
			case "set_multi_selection":
				cells[1]["Text"] = "existing"
				rejectTarget("values", []string{"first", "second"}, "MULTI_UNAVAILABLE")
				if cells[0]["Text"] != "" || cells[1]["Text"] != "existing" {
					t.Fatal("preflight changed a multi-selection cell")
				}
				cells[1]["Text"] = ""
			}
			if n == "handle_dialog" || n == "select_layout" {
				args["title"] = "其他窗口"
				if r := run(); r["code"] != "DIALOG_MISMATCH" || effects != 0 {
					t.Fatal("dialog title", r, effects)
				}
				args["title"] = "中文窗口"
			}
			if n == "handle_dialog" || n == "select_menu" {
				args["label"] = "其他按钮"
				if r := run(); r["code"] != "CONTROL_MISMATCH" || effects != 0 {
					t.Fatal("control label", r, effects)
				}
				args["label"] = "OK"
			}
			ro = true
			if !spec.ReadOnly {
				if r := run(); r["code"] != "READ_ONLY" || effects != 0 {
					t.Fatal(r)
				}
				ro = false
				broken = true
				if n == "set_multi_selection" {
					cells[1]["Text"] = "existing"
				}
				if r := run(); r["ok"] == true || r["next_action"] != "stop" || effects > 1 || cells[0]["Text"] != "" {
					t.Fatal("failure", r, effects)
				}
				cells[1]["Text"] = ""
				broken = false
				effects = 0
			}
			for _, key := range []string{"control_id", "table_id", "input_id"} {
				if path, ok := args[key].(string); ok {
					args[key] = f.id.id + "/" + path
				}
			}
			if r := run(); r["ok"] != true || strings.Contains(fmt.Sprint(r), "private") || r["title"] != nil {
				t.Fatal("success", r)
			}
			if n == "set_multi_selection" && (cells[0]["Text"] != "private" || cells[1]["Text"] != "001") {
				t.Fatal("multi")
			}
			if n == "wait_for_screen" {
				args["screen_number"] = 101
				if run()["code"] != "SCREEN_TIMEOUT" {
					t.Fatal("timeout")
				}
				f.modal = true
				if r := run(); r["code"] != "UNEXPECTED_DIALOG" {
					t.Fatal("unexpected dialog", r)
				}
			}
			if n == "select_menu" || n == "open_table_cell" {
				f.modal = false
				args["target_screen"] = 101
				if r := run(); r["code"] != "RESULT_UNVERIFIED" || r["partial"] != true || r["next_action"] != "stop" {
					t.Fatal("target mismatch", r)
				}
			}
		})
	}
}

func TestInteractionControlKinds(t *testing.T) {
	for _, tc := range []struct {
		typ, subtype, want string
		accept             bool
	}{
		{"GuiGridView", "", "GuiGridView", true},
		{"GuiShell", "GridView", "GuiGridView", true},
		{"GuiTree", "", "GuiTree", true},
		{"GuiShell", "Tree", "GuiTree", true},
		{"GuiShell", "Tree", "GuiGridView", false},
		{"GuiShell", "", "GuiGridView", false},
	} {
		t.Run(tc.typ+tc.subtype+tc.want, func(t *testing.T) {
			const session = "/app/con[0]/ses[0]"
			const id = "wnd[0]/usr/shell"
			x := mockProps(Result{"Id": session + "/" + id, "Type": tc.typ, "SubType": tc.subtype})
			b := &binding{id: identity{id: session}, sess: fake(func(m int16, k string, p ...any) (any, error) { return x, nil })}
			for _, path := range []string{id, session + "/" + id} {
				y, e := control(b, path, "wnd[0]", tc.want)
				if (e == nil) != tc.accept {
					t.Fatal(path, e)
				}
				if y != nil {
					y.release()
				}
			}
		})
	}
	for _, win := range []string{"wnd[0]", "wnd[2]", "wnd[10]"} {
		if !windowID(win) {
			t.Fatal(win)
		}
	}
	for _, win := range []string{"", "wnd[", "wnd[]", "wnd[-1]", "wnd[01]", "wnd[1]/usr", "wnd[2147483648]"} {
		if windowID(win) {
			t.Fatal(win)
		}
	}
}

func TestInteractionSelectionChanged(t *testing.T) {
	for _, tc := range []string{"success", "selection not applied", "screen changed"} {
		t.Run(tc, func(t *testing.T) {
			f := fixtureSAP(t)
			f.c.readonly = func() bool { return false }
			if r := f.run("connect_existing", "{}"); r["ok"] != true {
				t.Fatal(r)
			}
			b := f.c.binding
			const id = "wnd[0]/usr/grid"
			props := Result{"Id": f.id.id + "/" + id, "Type": "GuiShell", "SubType": "GridView", "RowCount": 3, "SelectedRows": ""}
			writes, notifications := 0, 0
			stable := true
			x := fake(func(m int16, k string, p ...any) (any, error) {
				if m == set && k == "SelectedRows" {
					writes++
					if tc == "screen changed" {
						stable = false
					}
					if tc == "selection not applied" {
						return nil, nil
					}
				}
				if k == "SelectionChanged" {
					notifications++
					return nil, nil
				}
				return mockProps(props).invoke(m, k, p...)
			})
			b.sess = fake(func(m int16, k string, p ...any) (any, error) {
				if k == "FindById" && p[0] == id {
					return x, nil
				}
				return f.invoke(m, k, p...)
			})
			before, e := f.c.reportScreen(b)
			if e != nil {
				t.Fatal(e)
			}
			a := args{strings: map[string]string{"control_id": id}, columns: []string{"0", "1"}}
			r := f.c.gridAction(b, x, "sap_select_table_rows", a, before, func() bool { return stable })
			if tc == "success" {
				if r["ok"] != true || notifications != 1 || writes != 1 {
					t.Fatal(r, writes, notifications)
				}
			} else if r["code"] != "RESULT_UNVERIFIED" || r["partial"] != true || notifications != 0 || writes != 1 {
				t.Fatal(r, writes, notifications)
			}
		})
	}
}

func TestInteractionModeChangeBeforeEffect(t *testing.T) {
	f := fixtureSAP(t)
	locked, effects := false, 0
	f.c.readonly = func() bool { return locked }
	if r := f.run("connect_existing", "{}"); r["ok"] != true {
		t.Fatal(r)
	}
	const id = "wnd[0]/usr/combo"
	x := fake(func(m int16, k string, p ...any) (any, error) {
		if m == set {
			effects++
		}
		if k == "Id" {
			locked = true
			return f.id.id + "/" + id, nil
		}
		return mockProps(Result{"Type": "GuiComboBox", "Key": ""}).invoke(m, k, p...)
	})
	f.c.binding.sess = fake(func(m int16, k string, p ...any) (any, error) {
		if k == "FindById" && p[0] == id {
			return x, nil
		}
		return f.invoke(m, k, p...)
	})
	raw, _ := json.Marshal(Result{"control_id": id, "option_key": "X"})
	r := f.c.secure(Request{"sap_select_dropdown", raw})
	if r["code"] != "SCREEN_CHANGED" || r["next_action"] != "stop" || effects != 0 {
		t.Fatal(r, effects)
	}
}

func TestInteractionNestedDialog(t *testing.T) {
	for _, tc := range []struct {
		name, typ string
		finish    int
		code      string
	}{
		{"parent window", "GuiModalWindow", 1, ""},
		{"same window", "GuiModalWindow", 2, "RESULT_UNVERIFIED"},
		{"unexpected parent", "GuiModalWindow", 0, "RESULT_UNVERIFIED"},
		{"modeless window", "GuiMainWindow", 1, "DIALOG_MISMATCH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixtureSAP(t)
			f.c.readonly = func() bool { return false }
			if r := f.run("connect_existing", "{}"); r["ok"] != true {
				t.Fatal(r)
			}
			index, presses := 2, 0
			const id = "wnd[2]/usr/button"
			f.c.binding.sess = fake(func(m int16, k string, p ...any) (any, error) {
				if k == "ActiveWindow" {
					return mockProps(Result{"Id": fmt.Sprintf("%s/wnd[%d]", f.id.id, index), "Text": "确认", "Type": tc.typ}), nil
				}
				if k == "FindById" && p[0] == id {
					return fake(func(m int16, k string, p ...any) (any, error) {
						if k == "Press" {
							presses++
							index = tc.finish
							return nil, nil
						}
						return mockProps(Result{"Id": f.id.id + "/" + id, "Type": "GuiButton", "Text": "确定"}).invoke(m, k, p...)
					}), nil
				}
				return f.invoke(m, k, p...)
			})
			raw, _ := json.Marshal(Result{"control_id": id, "title": "确认", "label": "确定"})
			r := f.c.secure(Request{"sap_handle_dialog", raw})
			if tc.code == "" {
				if r["ok"] != true || presses != 1 {
					t.Fatal(r, presses)
				}
			} else if r["code"] != tc.code || r["next_action"] != "stop" || (tc.code == "DIALOG_MISMATCH" && presses != 0) || presses > 1 {
				t.Fatal(r, presses)
			}
		})
	}
}

func TestInteractionWaitArguments(t *testing.T) {
	for _, bad := range []string{
		`{"transaction":"SU3","window":"wnd[0]","screen_number":100,"wait_seconds":-1}`,
		`{"transaction":"SU3","window":"wnd[0]","screen_number":100,"wait_seconds":21}`,
		`{"transaction":"SU3","window":"wnd[0]","screen_number":"0100"}`,
		`{"transaction":"SU3","window":"wnd[]","screen_number":100}`,
	} {
		c := &controller{}
		r := c.secure(Request{"sap_wait_for_screen", json.RawMessage(bad)})
		if r["code"] != "INVALID_ARGUMENT" || r["next_action"] != "stop" {
			t.Fatal(bad, r)
		}
	}
}

func TestInteractionWaitStops(t *testing.T) {
	for _, tc := range []struct{ name, code string }{
		{"busy", "SCREEN_TIMEOUT"},
		{"SAP error", "SAP_ERROR"},
		{"session changed", "SESSION_CHANGED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixtureSAP(t)
			f.c.readonly = func() bool { return true }
			if r := f.run("connect_existing", "{}"); r["ok"] != true {
				t.Fatal(r)
			}
			if tc.name == "busy" {
				f.busy = true
			}
			if tc.name == "session changed" {
				f.id.client = "900"
			}
			effects := 0
			f.c.binding.sess = fake(func(m int16, k string, p ...any) (any, error) {
				if m == set || m == call && k != "FindById" {
					effects++
				}
				if tc.name == "SAP error" && k == "FindById" && strings.HasSuffix(p[0].(string), "/sbar") {
					return mockProps(Result{"MessageType": "E", "Text": "failed", "MessageId": "01", "MessageNumber": "10"}), nil
				}
				return f.invoke(m, k, p...)
			})
			raw := json.RawMessage(`{"transaction":"SESSION_MANAGER","screen_number":100,"window":"wnd[0]","wait_seconds":0}`)
			r := f.c.secure(Request{"sap_wait_for_screen", raw})
			if r["code"] != tc.code || r["next_action"] != "stop" || effects != 0 {
				t.Fatal(r, effects)
			}
		})
	}
}

func TestInteractionFilterScreenChange(t *testing.T) {
	f := fixtureSAP(t)
	f.c.readonly = func() bool { return false }
	if r := f.run("connect_existing", "{}"); r["ok"] != true {
		t.Fatal(r)
	}
	f.modal = true
	const input = "wnd[1]/usr/ctxtK-LOW"
	effects := 0
	f.c.binding.sess = fake(func(m int16, k string, p ...any) (any, error) {
		if k == "FindById" && p[0] == input {
			return fake(func(m int16, k string, p ...any) (any, error) {
				if k == "Id" {
					f.modal = false
				}
				if m == set {
					effects++
				}
				return mockProps(Result{"Id": f.id.id + "/" + input, "Type": "GuiCTextField", "Text": ""}).invoke(m, k, p...)
			}), nil
		}
		if k == "FindById" && p[0] == "wnd[1]/tbar[0]/btn[0]" {
			return mockProps(Result{"Id": f.id.id + "/wnd[1]/tbar[0]/btn[0]", "Type": "GuiButton", "IconName": "B_OKAY"}), nil
		}
		return f.invoke(m, k, p...)
	})
	a := args{strings: map[string]string{"input_id": input, "title": "中文窗口", "filter_value": "private"}}
	if f.c.applyFilter(f.c.binding, a) || effects != 0 {
		t.Fatal("screen changed before filter write", effects)
	}
}
