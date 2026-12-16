package sap

import (
	"encoding/json"
	"fmt"
	"github.com/xuri/excelize/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestColleagueExport(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	os.MkdirAll(Home(), 0700)
	if e := os.WriteFile(filepath.Join(Home(), "export-dir"), []byte(dir), 0600); e != nil {
		t.Fatal(e)
	}
	c, g := tableController(t)
	g.rows = 1662
	calls := 0
	c.confirm = func(string) bool { calls++; return true }
	run := func(n string, v Result) Result { raw, _ := json.Marshal(v); return c.secure(Request{"sap_" + n, raw}) }
	start := func() Result { return run("export_excel", Result{"table_id": "grid", "columns": []string{"MATNR"}}) }
	r := start()
	id := r["job_id"]
	if id == nil {
		t.Fatal(r)
	}
	if x := start(); x["job_id"] != id || x["reused"] != true {
		t.Fatal(x)
	}
	for _, rows := range []int{128, 384, 768, 1024} {
		for c.job.rows < rows && c.job.state == "running" {
			c.advance()
		}
		if x := run("get_export_status", Result{"job_id": id, "wait_seconds": 0}); x["rows"] != rows || x["terminal"] != false {
			t.Fatal(x)
		}
	}
	r = run("get_export_status", Result{"job_id": id})
	if r["rows"] != 1662 || r["terminal"] != true || r["next_action"] != "report_to_user_and_stop" || r["message"] == nil {
		t.Fatal(r)
	}
	if x := start(); x["reused"] != true || x["job_id"] != id || calls != 1 {
		t.Fatal(x, calls)
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 1 {
		t.Fatal(files)
	}
	path := filepath.Join(dir, c.job.filename)
	f, e := excelize.OpenFile(path)
	if e != nil {
		t.Fatal(e)
	}
	rows, e := f.GetRows("Sheet1")
	f.Close()
	if e != nil || len(rows) != 1663 {
		t.Fatal(len(rows), e)
	}
	other := newController()
	if x := other.jobStatus(c.job.id, false); x["state"] != "completed" {
		t.Fatal(x)
	}
	first := c.job
	second := run("export_excel", Result{"table_id": "grid", "max_rows": 10})
	if second["job_id"] == id || second["state"] != "running" {
		t.Fatal(second)
	}
	if x := run("get_export_status", Result{"job_id": second["job_id"]}); x["rows"] != 10 || x["state"] != "completed" {
		t.Fatal(x)
	}
	if x := start(); x["job_id"] != id || x["reused"] != true || calls != 2 {
		t.Fatal(x, calls)
	}
	if len(RecentExports()) != 2 {
		t.Fatal("missing history")
	}
	c.confirm = func(string) bool { calls++; return false }
	g.formula = true
	if x := start(); x["code"] != "CONSENT_DENIED" || x["next_action"] != "stop" {
		t.Fatal(x)
	}
	g.formula = false
	first.updated = time.Now().Add(-11 * time.Minute)
	if x := start(); x["code"] != "CONSENT_DENIED" {
		t.Fatal(x)
	}
	first.updated = time.Now()
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if x := start(); x["code"] != "CONSENT_DENIED" {
		t.Fatal(x)
	}
	if other.jobStatus(first.id, false)["state"] != "unavailable" {
		t.Fatal("missing file")
	}
	c.confirm = func(string) bool { return true }
	start()
	if x := other.jobStatus(c.job.id, false); x["state"] != "running" {
		t.Fatal(x)
	}
	raw, _ := json.Marshal(Result{"job_id": c.job.id, "wait_seconds": 1})
	since := time.Now()
	if x := other.secure(Request{"sap_get_export_status", raw}); x["state"] != "running" || time.Since(since) < 900*time.Millisecond {
		t.Fatal(x)
	}
	c.job.guard.close()
	if x := other.jobStatus(c.job.id, false); x["state"] != "interrupted" {
		t.Fatal(x)
	}
	c.job.close("cancelled")
}
func TestQueryWorkflow(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	f := fixtureSAP(t)
	f.id.system = "DEV"
	f.id.client = "600"
	f.run("connect_existing", "{}")
	c := f.c
	c.readonly = func() bool { return false }
	calls := 0
	c.confirm = func(string) bool { calls++; return true }
	if e := SaveReportRules([]ReportRule{{System: "DEV", Client: "600", Code: "ZDEMO01"}}); e != nil {
		t.Fatal(e)
	}
	screen := 1000
	modeTest := ""
	values := map[string]any{}
	c.binding.sess = fake(func(m int16, k string, a ...any) (any, error) {
		switch k {
		case "Info":
			return mockProps(Result{"Transaction": "ZDEMO01", "Program": "ZDEMO01", "ScreenNumber": screen}), nil
		case "FindById":
			id := a[0].(string)
			if id == executeReport {
				return mockProps(Result{"Id": f.id.id + "/" + id, "Type": "GuiButton", "Text": "", "Tooltip": "Execute(F8)", "IconName": "B_EXEC"}), nil
			}
			return fake(func(mode int16, key string, p ...any) (any, error) {
				switch key {
				case "Id":
					return f.id.id + "/" + id, nil
				case "Type":
					if reportCheck.MatchString(id) && modeTest != "wrong-type" {
						return "GuiCheckBox", nil
					}
					return "GuiTextField", nil
				case "Text", "Selected":
					if mode == set {
						values[id] = p[0]
						if modeTest == "change" {
							screen = 1001
						}
						if modeTest == "mismatch" {
							values[id] = "private-different"
						}
					}
					if values[id] == nil {
						return "", nil
					}
					return values[id], nil
				}
				return nil, nil
			}), nil
		}
		return f.invoke(m, k, a...)
	})
	run := func(name string, v Result) Result {
		b, _ := json.Marshal(v)
		return c.secure(Request{"sap_" + name, b})
	}
	fields := Result{}
	for i := 0; i < 50; i++ {
		fields[fmt.Sprintf("wnd[0]/usr/txtP_%d", i)] = "private-value"
	}
	id := "wnd[0]/usr/txtP_1"
	r := run("set_batch_fields", Result{"fields": fields})
	if r["ok"] != true || r["set"].(Result)[id].(Result)["matched"] != true {
		t.Fatal(r)
	}
	fields[id] = "wrong"
	values[id] = ""
	r = run("check_query_fields", Result{"fields": fields})
	if r["ok"] != true || r["terminal"] != true || r["matched"] != false || len(r["checks"].([]Result)) != 50 || strings.Contains(fmt.Sprint(r), "private-value") {
		t.Fatal(r)
	}
	for _, row := range r["checks"].([]Result) {
		if row["field_id"] == id && (row["matched"] != false || row["empty"] != true) {
			t.Fatal(row)
		}
	}
	for _, v := range []bool{true, false} {
		if r = run("select_checkbox", Result{"checkbox_id": "wnd[0]/usr/chkP_TEST", "selected": v}); r["matched"] != true || calls != 0 {
			t.Fatal(r, calls)
		}
	}
	ids := Result{"field_ids": []string{id, "wnd[0]/usr/txtP_2"}}
	r = run("read_fields", ids)
	if calls != 1 || r["ok"] != true || r["values"].(Result)["wnd[0]/usr/txtP_2"] != "private-value" {
		t.Fatal(r, calls)
	}
	c.confirm = func(string) bool { return false }
	if r = run("read_fields", ids); r["values"] != nil || r["terminal"] != true {
		t.Fatal(r)
	}
	for _, scenario := range []string{"wrong-type", "change", "nonstandard", "mismatch"} {
		screen = 1000
		modeTest = scenario
		c.confirm = func(string) bool { calls++; return false }
		before := calls
		check := Result{"checkbox_id": "wnd[0]/usr/chkP_TEST", "selected": true}
		switch scenario {
		case "nonstandard":
			screen = 1001
			r = run("check_query_fields", Result{"fields": fields})
			if r["code"] != "FILTER_UNAVAILABLE" || r["checks"] != nil {
				t.Fatal(r)
			}
			r = run("select_checkbox", check)
			if calls != before+1 || r["code"] != "CONSENT_DENIED" {
				t.Fatal(r, calls)
			}
		case "mismatch":
			r = run("set_batch_fields", Result{"fields": Result{"wnd[0]/usr/txtP_81": "a", "wnd[0]/usr/txtP_82": "b"}})
			if r["code"] != "FILTER_MISMATCH" || r["partial"] != true || values["wnd[0]/usr/txtP_82"] != nil || strings.Contains(fmt.Sprint(r), "private-different") {
				t.Fatal(r)
			}
		default:
			r = run("select_checkbox", check)
			if calls != before || (scenario == "change" && r["code"] != "QUERY_INTERRUPTED") || (scenario == "wrong-type" && r["code"] != "SCREEN_CHANGED") {
				t.Fatal(scenario, r)
			}
		}
		if r["terminal"] != true || r["next_action"] != "stop" {
			t.Fatal(scenario, r)
		}
	}
}

func TestExportHistoryFailure(t *testing.T) {
	for _, phase := range []string{"start", "progress", "finish", "corrupt"} {
		t.Run(phase, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			dir := t.TempDir()
			if err := os.MkdirAll(Home(), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(Home(), "export-dir"), []byte(dir), 0600); err != nil {
				t.Fatal(err)
			}
			c, g := tableController(t)
			g.rows = 300
			c.confirm = func(string) bool { return true }
			block := func() {
				if err := os.WriteFile(historyRoot(), []byte("blocked"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "start" {
				block()
			}
			raw, _ := json.Marshal(Result{"table_id": "grid"})
			r := c.secure(Request{"sap_export_excel", raw})
			if phase == "start" {
				if r["code"] != "HISTORY_WRITE" || c.job != nil || r["terminal"] != true {
					t.Fatal(r)
				}
				return
			}
			if r["state"] != "running" {
				t.Fatal(r)
			}
			j := c.job
			defer j.close("cancelled")
			if phase == "corrupt" {
				path := filepath.Join(historyRoot(), j.id+".json")
				if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
				if x := newController().jobStatus(j.id, false); x["code"] != "UNKNOWN_JOB" || len(RecentExports()) != 0 {
					t.Fatal(x)
				}
				return
			}
			if err := os.Rename(historyRoot(), historyRoot()+"-old"); err != nil {
				t.Fatal(err)
			}
			block()
			if phase == "progress" {
				j.updated = time.Now().Add(-5 * time.Second)
			}
			for j.state == "running" {
				c.advance()
			}
			x := c.jobStatus(j.id, false)
			if x["state"] != "failed" || x["failure_code"] != "HISTORY_WRITE" || x["file_name"] != nil || len(c.completed) != 0 || x["next_action"] != "stop" {
				t.Fatal(x)
			}
			files, err := os.ReadDir(dir)
			if err != nil || (phase == "progress" && len(files) != 0) || (phase == "finish" && len(files) != 1) {
				t.Fatal(files, err)
			}
		})
	}
}
