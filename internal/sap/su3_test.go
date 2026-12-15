package sap

import (
	"fmt"
	"strings"
	"testing"
)

func TestSU3Structure(t *testing.T) {
	for _, scenario := range []string{"ok", "startUncertain", "wrongStart", "modal", "wrongPage", "popup", "changed", "session", "locked", "readonly", "returnFailed"} {
		t.Run(scenario, func(t *testing.T) {
			f := fixtureSAP(t)
			c := f.c
			if r := f.run("connect_existing", "{}"); r["ok"] != true {
				t.Fatal(r)
			}
			entered, back, scanned := false, false, false
			c.readonly = func() bool { return scenario == "readonly" || scenario == "locked" && scanned }
			c.confirm = func(string) bool { t.Fatal("unexpected confirmation"); return false }
			c.binding.sess = fake(func(m int16, k string, a ...any) (any, error) {
				switch k {
				case "StartTransaction":
					if entered || len(a) != 1 || a[0] != "SU3" {
						t.Fatal(k, a)
					}
					entered = true
					if scenario == "startUncertain" {
						return nil, fmt.Errorf("private")
					}
					return nil, nil
				case "Info":
					if entered && (!back || scenario == "returnFailed") {
						sn := 1100
						if scenario == "wrongPage" {
							sn = 1200
						}
						return mockProps(Result{"Transaction": "SU3", "Program": "SAPLSUID_MAINTENANCE", "ScreenNumber": sn}), nil
					}
					if scenario == "wrongStart" {
						return mockProps(Result{"Transaction": "OTHER"}), nil
					}
				case "ActiveWindow":
					id, title := "wnd[0]", "private"
					if scenario == "modal" || scenario == "popup" && entered {
						id = "wnd[1]"
					}
					if scenario == "changed" && scanned {
						title = "different"
					}
					return fake(func(_ int16, prop string, _ ...any) (any, error) {
						switch prop {
						case "Children":
							scanned = true
							if scenario == "session" {
								f.id.user = "OTHER"
							}
							return collectionOf(mockProps(Result{"Type": "GuiTextField", "Id": "field", "Text": "private"}), mockProps(Result{"Type": "GuiPasswordField", "Id": "private"})), nil
						case "Text":
							return title, nil
						case "Id":
							return id, nil
						}
						return "", nil
					}), nil
				case "FindById":
					if a[0] == "wnd[0]" {
						return fake(func(_ int16, method string, args ...any) (any, error) {
							if method != "SendVKey" || len(args) != 1 || args[0] != 3 || back || !scanned {
								t.Fatal(method, args)
							}
							back = true
							return nil, nil
						}), nil
					}
				}
				return f.invoke(m, k, a...)
			})
			run := func(raw string) Result { return c.secure(Request{"sap_run_query_template", []byte(raw)}) }
			if r := run(`{"template_id":"su3_structure","tcode":"OTHER"}`); r["ok"] == true || entered {
				t.Fatal(r)
			}
			r := run(`{"template_id":"su3_structure"}`)
			if strings.Contains(fmt.Sprint(r), "private") {
				t.Fatal(r)
			}
			switch scenario {
			case "ok":
				if !back || r["ok"] != true || r["count"] != 1 || r["transaction"] != "SESSION_MANAGER" {
					t.Fatal(r)
				}
				asked := 0
				c.confirm = func(string) bool { asked++; return false }
				for _, label := range []string{"保存", "提交", "过账"} {
					f.values["button.Text"] = label
					if denied := c.secure(Request{"sap_press_button", []byte(`{"button_id":"B"}`)}); denied["code"] != "CONSENT_DENIED" {
						t.Fatal(denied)
					}
				}
				if asked != 3 || len(f.log) != 0 {
					t.Fatal(asked, f.log)
				}
			case "startUncertain":
				if !entered || back || scanned || r["code"] != "QUERY_INTERRUPTED" || r["partial"] != true {
					t.Fatal(r, entered, back, scanned)
				}
			case "wrongStart", "modal", "readonly":
				if entered || r["ok"] == true {
					t.Fatal(r)
				}
			default:
				if !entered || back != (scenario == "returnFailed") || r["partial"] != true || r["controls"] != nil || r["code"] != "QUERY_INTERRUPTED" {
					t.Fatal(r, entered, back)
				}
			}
		})
	}
}
