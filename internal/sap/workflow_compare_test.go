package sap

import (
	"encoding/json"
	"fmt"
	"github.com/xuri/excelize/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkflowComparison(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	if err := os.MkdirAll(Home(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Home(), "export-dir"), []byte(dir), 0600); err != nil {
		t.Fatal(err)
	}
	f := fixtureSAP(t)
	c := f.c
	c.readonly = func() bool { return false }
	calls := []string{}
	run := func(name string, a Result) Result {
		calls = append(calls, name)
		raw, _ := json.Marshal(a)
		r := c.secure(Request{"sap_" + name, raw})
		if r["ok"] != true || r["partial"] == true {
			t.Fatal(name, r)
		}
		return r
	}
	run("connect_existing", Result{})
	const fieldID = "wnd[0]/usr/txtP_ID"
	const tableID = "wnd[0]/usr/grid"
	grid := fixture{rows: 10, height: 10, bad: -1}
	sn := 1000
	presses := 0
	fld := Result{"Id": f.id.id + "/" + fieldID, "Changeable": true, "Type": "GuiTextField", "Text": ""}
	btn := fake(func(m int16, k string, p ...any) (any, error) {
		if k == "Press" {
			sn = 2000
			presses++
			return nil, nil
		}
		return mockProps(Result{"Id": f.id.id + "/" + executeReport, "Type": "GuiButton", "Text": "", "Tooltip": "Execute(F8)", "Changeable": true, "IconName": "B_EXEC"}).invoke(m, k, p...)
	})
	c.binding.sess = fake(func(m int16, k string, p ...any) (any, error) {
		switch k {
		case "Info":
			return mockProps(Result{"SystemName": f.id.system, "Client": f.id.client, "User": f.id.user, "SessionNumber": 1, "SystemNumber": "01", "Language": "ZH", "Transaction": "ZDEMO", "Program": "ZDEMO", "ScreenNumber": sn}), nil
		case "ActiveWindow":
			child := mockProps(fld)
			if sn == 2000 {
				child = mockProps(Result{"Id": f.id.id + "/" + tableID, "Type": "GuiGridView"})
			}
			return mockProps(Result{"Id": f.id.id + "/wnd[0]", "Type": "GuiMainWindow", "Text": "demo", "Children": collectionOf(child)}), nil
		case "FindById":
			switch p[0] {
			case executeReport:
				return btn, nil
			case fieldID:
				return mockProps(fld), nil
			case tableID:
				return grid.grid(), nil
			}
		}
		return f.invoke(m, k, p...)
	})
	inspect := func(expected int, controlID string, r Result) {
		if r == nil {
			r = run("inspect_context", Result{})
		}
		if r["selection_screen"] != (expected == 1000) {
			t.Fatal(r)
		}
		if r["system"] != f.id.system || r["popup"] != false || r["screen_number"] != expected || r["transaction"] != "ZDEMO" || r["message_type"] != "S" || !strings.Contains(fmt.Sprint(r["controls"]), controlID) {
			t.Fatal(r)
		}
	}
	for i := 1; i <= 2; i++ {
		sn = 1000
		value := fmt.Sprintf("00%d", i)
		grid.values = map[int]string{0: value}
		inspect(1000, fieldID, nil)
		r := run("set_batch_fields", Result{"fields": Result{fieldID: value}})
		if r["set"].(Result)[fieldID].(Result)["matched"] != true || fld["Text"] != value {
			t.Fatal(r)
		}
		inspect(2000, tableID, run("send_key", Result{"key": "F8"}))
		job := run("export_excel", Result{"table_id": tableID, "columns": []string{"MATNR"}})
		done := run("get_export_status", Result{"job_id": job["job_id"]})
		if done["terminal"] != true || done["state"] != "completed" || done["rows"] != 10 {
			t.Fatal(done)
		}
		book, e := excelize.OpenFile(filepath.Join(dir, c.job.filename))
		if e != nil {
			t.Fatal(e)
		}
		cell, e := book.GetCellValue(book.GetSheetName(0), "A2")
		book.Close()
		if e != nil || cell != value {
			t.Fatal(cell, e)
		}
	}
	files, e := os.ReadDir(dir)
	if e != nil || len(files) != 2 || presses != 2 {
		t.Fatal(e, len(files), presses)
	}
	t.Logf("version=%s calls=%d reports=%d files=%d trace=%v", Version, len(calls), presses, len(files), calls)
	{
		if len(calls) > 11 {
			t.Fatalf("workflow call regression: %d", len(calls))
		}
		if _, e := os.Stat(legacyPath()); !os.IsNotExist(e) {
			t.Fatal("unexpected rules")
		}
		sn = 1000
		run("execute_transaction", Result{"tcode": "ZDEMO"})
		if r := run("check_query_fields", Result{"fields": Result{fieldID: "002"}}); r["matched"] != true {
			t.Fatal(r)
		}
	}
}
