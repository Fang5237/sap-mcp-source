package sap

import (
	"os"
	"reflect"
	"testing"
)

func TestReportRulesStore(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	r := ReportRule{System: "DEV", Client: "600", Code: "ZDEMO01"}
	rs := []ReportRule{r}
	if err := SaveReportRules(rs); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]ReportRule{{r, r}, {{System: "LS", Client: "600", Code: "ABC"}}, {{System: "DEV", Client: "6AA", Code: "ABC"}}, {{System: "DEV", Client: "600", Code: "/nOTHER"}}, {{System: "DEV", Client: "600", Code: "Z;SAVE"}}, {{System: "DEV", Client: "600", Code: "Z", Program: "Z", Fields: []string{"wnd[0]/tbar[0]/okcd"}}}} {
		if SaveReportRules(bad) == nil {
			t.Fatal(bad)
		}
	}
	if got, e := ReportRules(); e != nil || !reflect.DeepEqual(got, rs) {
		t.Fatal(got, e)
	}
	for _, data := range []string{"null", "[", "[] {}", `[{"System":"DEV","Client":"600","Code":"ZDEMO01","Disabld":true}]`} {
		if e := os.WriteFile(rulesFile(), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := ReportRules(); e == nil {
			t.Fatal(data)
		}
	}
}
func TestInspectReport(t *testing.T) {
	for _, scenario := range []string{"ok", "multiple", "late", "modal", "changed", "session"} {
		t.Run(scenario, func(t *testing.T) {
			f := fixtureSAP(t)
			f.modal = scenario == "modal"
			scanned := false
			f.c.apps = func() ([]node, error) {
				if scenario == "multiple" || scenario == "late" && scanned {
					return []node{f.app, f.app}, nil
				}
				return []node{f.app}, nil
			}
			field := fake(func(m int16, k string, a ...any) (any, error) {
				scanned = true
				if scenario == "session" {
					f.id.session = "other"
				}
				switch k {
				case "Type":
					return "GuiCTextField", nil
				case "Id":
					return f.id.id + "/wnd[0]/usr/ctxtS_DATE-LOW", nil
				}
				t.Fatal(k)
				return nil, nil
			})
			f.sess = fake(func(m int16, k string, a ...any) (any, error) {
				switch k {
				case "Info":
					prog := "ZPROG"
					if scenario == "changed" && scanned {
						prog = "OTHER"
					}
					return mockProps(Result{"SystemName": f.id.system, "Client": f.id.client, "User": f.id.user, "SessionNumber": 1, "SystemNumber": "01", "Language": "ZH", "Transaction": "ZABC", "Program": prog, "ScreenNumber": 1000}), nil
				case "FindById":
					switch a[0] {
					case executeReport:
						return mockProps(Result{"Id": f.id.id + "/" + executeReport, "Type": "GuiButton", "Text": "", "IconName": "B_EXEC", "Tooltip": "执行 (F8)"}), nil
					case "wnd[0]/usr":
						return mockProps(Result{"Children": collectionOf(field, mockProps(Result{"Type": "GuiCheckBox", "Id": f.id.id + "/wnd[0]/usr/chkP_TEST"}))}), nil
					}
				}
				return f.invoke(m, k, a...)
			})
			r, e := f.c.inspectReport()
			if len(f.log) != 0 {
				t.Fatal(f.log)
			}
			if scenario == "ok" {
				if e != nil || r.Code != "ZABC" || r.Program != "ZPROG" || len(r.Fields) != 2 || r.Fields[0] != "wnd[0]/usr/chkP_TEST" {
					t.Fatal(r, e)
				}
			} else if e == nil {
				t.Fatal(r)
			}
		})
	}
}
