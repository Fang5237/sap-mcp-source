package sap

import (
	"errors"
	"strings"
	"testing"
)

func TestZDEMO01(t *testing.T) {
	for _, scenario := range []string{"ok", "manual", "readonly", "otherSystem", "otherClient", "modal", "otherProgram", "resultPage", "changed", "startError", "wrongControl", "save", "submit", "post", "changedButton", "mixedBatch"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			if err := SaveReportRules([]ReportRule{{System: "DEV", Client: "600", Code: "ZDEMO01", Program: "ZDEMO01", Fields: []string{"wnd[0]/usr/ctxtS_ERDAT-LOW", "wnd[0]/usr/ctxtS_ERDAT-HIGH", "wnd[0]/usr/txtS_ERNAM-LOW"}}}); err != nil {
				t.Fatal(err)
			}
			if scenario == "manual" {
				if err := SaveReportRules([]ReportRule{{System: "DEV", Client: "600", Code: "ZDEMO01"}}); err != nil {
					t.Fatal(err)
				}
			}
			f := fixtureSAP(t)
			f.id.system = "DEV"
			f.id.client = "600"
			if scenario == "otherSystem" {
				f.id.system = "PRD"
			}
			if scenario == "otherClient" {
				f.id.client = "601"
			}
			if r := f.run("connect_existing", "{}"); r["ok"] != true {
				t.Fatal(r)
			}
			c := f.c
			starts, sets, presses, checks := 0, 0, 0, 0
			entered := scenario != "ok" && scenario != "manual" && scenario != "startError"
			c.readonly = func() bool { return scenario == "readonly" }
			f.modal = scenario == "modal"
			c.binding.sess = fake(func(m int16, k string, a ...any) (any, error) {
				switch k {
				case "Info":
					if !entered {
						return mockProps(Result{"Transaction": "SESSION_MANAGER", "Program": "SAPLSMTR_NAVIGATION", "ScreenNumber": 100}), nil
					}
					prog := "ZDEMO01"
					if scenario == "otherProgram" {
						prog = "OTHER"
					}
					num := 1000
					if scenario == "resultPage" {
						num = 2000
					}
					return mockProps(Result{"Transaction": "ZDEMO01", "Program": prog, "ScreenNumber": num}), nil
				case "StartTransaction":
					starts++
					if a[0] != "ZDEMO01" {
						t.Fatal(a)
					}
					entered = true
					if scenario == "startError" {
						return nil, errors.New("unknown")
					}
					return nil, nil
				case "FindById":
					id := a[0].(string)
					if id == executeReport || reportFilter.MatchString(id) {
						var written any
						return fake(func(mode int16, key string, params ...any) (any, error) {
							switch key {
							case "Id":
								if scenario == "wrongControl" {
									return "wrong", nil
								}
								return f.id.id + "/" + id, nil
							case "Type":
								if id == executeReport {
									return "GuiButton", nil
								}
								if strings.Contains(id, "/txt") {
									return "GuiTextField", nil
								}
								return "GuiCTextField", nil
							case "IconName":
								return "B_EXEC", nil
							case "Tooltip":
								return "执行   (F8)", nil
							case "Text":
								if mode == set {
									written = params[0]
									sets++
									return nil, nil
								}
								if id != executeReport {
									return written, nil
								}
								checks++
								if scenario == "changedButton" && checks > 1 {
									return "保存", nil
								}
								return map[string]string{"save": "保存", "submit": "提交", "post": "过账"}[scenario], nil
							case "Press":
								presses++
								return nil, nil
							}
							t.Fatal(key)
							return nil, nil
						}), nil
					}
				}
				return f.invoke(m, k, a...)
			})
			run := func(name, s string) Result { return c.secure(Request{"sap_" + name, []byte(s)}) }
			enter := func() Result { return run("execute_transaction", `{"tcode":"/nzdemo01"}`) }
			single := func() Result { return run("set_field", `{"field_id":"wnd[0]/usr/ctxtS_ERDAT-LOW","value":"20261201"}`) }
			key := func() Result { return run("send_key", `{"key":"EXECUTE"}`) }
			click := func() Result { return run("press_button", `{"button_id":"wnd[0]/tbar[1]/btn[8]"}`) }
			switch scenario {
			case "ok", "manual":
				for _, r := range []Result{enter(), enter(), single(), run("set_batch_fields", `{"fields":{"wnd[0]/usr/ctxtS_ERDAT-HIGH":"20261215","/app/con[0]/ses[0]/wnd[0]/usr/txtS_ERNAM-LOW":"demo"}}`), key(), click()} {
					if r["ok"] != true {
						t.Fatal(r)
					}
				}
				if starts != 1 || sets != 3 || presses != 2 {
					t.Fatal(starts, sets, presses)
				}
				return
			case "mixedBatch":
				r := run("set_batch_fields", `{"fields":{"wnd[0]/usr/ctxtS_ERDAT-LOW":"a","wnd[0]/usr/txtOTHER":"b"}}`)
				if r["ok"] != true || sets != 1 || len(f.log) != 1 {
					t.Fatal(r, sets)
				}
				return
			case "startError":
				if r := enter(); r["code"] != "QUERY_INTERRUPTED" || starts != 1 {
					t.Fatal(r)
				}
				return
			case "save", "submit", "post", "changedButton":
				a, _ := parse(Request{"sap_press_button", []byte(`{"button_id":"wnd[0]/tbar[1]/btn[8]"}`)})
				if x := c.reportAction("sap_press_button", a); x != nil && x["ok"] == true {
					t.Fatal(x)
				}

			case "changed":
				f.id.session = "changed"
				if single()["code"] != "SESSION_CHANGED" {
					t.Fatal("session")
				}
			default:
				if scenario == "readonly" {
					if single()["code"] != "READ_ONLY" {
						t.Fatal("read-only")
					}
					break
				}
				a, _ := parse(Request{"sap_set_field", []byte(`{"field_id":"wnd[0]/usr/ctxtS_ERDAT-LOW","value":"1"}`)})
				if x := c.reportAction("sap_set_field", a); x != nil && x["ok"] == true {
					t.Fatal(x)
				}

			}
			if sets+presses+starts != 0 || len(f.log) > 0 {
				t.Fatal(sets, presses, starts, f.log)
			}
		})
	}
}
