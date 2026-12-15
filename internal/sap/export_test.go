package sap

import (
	"encoding/json"
	"github.com/xuri/excelize/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportLifecycle(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	os.MkdirAll(Home(), 0700)
	if e := os.WriteFile(filepath.Join(Home(), "export-dir"), []byte(dir), 0600); e != nil {
		t.Fatal(e)
	}
	c, g := tableController(t)
	g.rows = 300
	g.formula = true
	c.confirm = func(string) bool { return true }
	start := func() {
		r := c.secure(Request{"sap_export_excel", []byte(`{"table_id":"grid","columns":["MATNR"],"start_row":1}`)})
		if r["state"] != "running" {
			t.Fatal(r)
		}
	}
	start()
	c.advance()
	if c.job.rows != 128 {
		t.Fatal(c.job.state, c.job.rows)
	}
	c.jobStatus(c.job.id, true)
	c.advance()
	files, _ := os.ReadDir(dir)
	if len(files) != 0 || c.job.state != "cancelled" {
		t.Fatal(files)
	}
	start()
	c.advance()
	g.rows++
	c.advance()
	if c.job.state != "failed" {
		t.Fatal(c.job.state)
	}
	g.rows--
	start()
	for i := 0; i < 4; i++ {
		c.advance()
	}
	if c.job.state != "completed" {
		t.Fatal(c.job.state)
	}
	b, e := excelize.OpenFile(filepath.Join(dir, c.job.id+".xlsx"))
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	if formula, e := b.GetCellFormula("Sheet1", "A3"); e != nil || formula != "" {
		t.Fatal(formula, e)
	}
	rows, e := b.GetRows("Sheet1")
	if e != nil || len(rows) != 300 || rows[2][0] != "=1+1" || rows[299][0] != "000299" || rows[1][0] != "000001" {
		t.Fatal(e, len(rows))
	}
}
func TestExtensionPolicy(t *testing.T) {
	if len(Tools()) != 29 {
		t.Fatal(len(Tools()))
	}
	seen := map[string]bool{}
	for _, s := range Tools() {
		if seen[s.Name] {
			t.Fatal(s.Name)
		}
		seen[s.Name] = true
	}
	c, _ := tableController(t)
	c.readonly = func() bool { return true }
	if r := c.secure(Request{"sap_run_query_template", []byte(`{"template_id":"selection_overview"}`)}); r["code"] != "READ_ONLY" {
		t.Fatal(r)
	}
	n := mockProps(Result{"Id": "wnd[0]/usr/txtF", "Type": "GuiTextField", "Text": "private"})
	r := inspectTree(n, "sap_find_control", "txtf")
	b, _ := json.Marshal(r)
	if r["count"] != 1 || strings.Contains(string(b), "private") {
		t.Fatal(r)
	}
}
