package sap

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"github.com/xuri/excelize/v2"
	"io"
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
	path := filepath.Join(dir, c.job.filename)
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	sheet, err := z.Open("xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer sheet.Close()
	xml, err := io.ReadAll(sheet)
	if err != nil || !strings.Contains(string(xml), `autoFilter ref="$A$1:$A$300"`) {
		t.Fatal("filter missing", err)
	}
	b, e := excelize.OpenFile(path)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	panes, err := b.GetPanes("Sheet1")
	if err != nil || !panes.Freeze || panes.TopLeftCell != "A2" {
		t.Fatal(panes, err)
	}
	width, err := b.GetColWidth("Sheet1", "A")
	if err != nil || width < 18 {
		t.Fatal(width, err)
	}
	if formula, e := b.GetCellFormula("Sheet1", "A3"); e != nil || formula != "" {
		t.Fatal(formula, e)
	}
	rows, e := b.GetRows("Sheet1")
	if e != nil || len(rows) != 300 || rows[2][0] != "=1+1" || rows[299][0] != "000299" || rows[1][0] != "000001" {
		t.Fatal(e, len(rows))
	}
}
func TestExtensionPolicy(t *testing.T) {
	if len(Tools()) != 31 {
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

func TestPublishCollision(t *testing.T) {
	dir := t.TempDir()
	j := exportJob{id: "SAP-test", dir: dir}
	existing := filepath.Join(dir, j.id+".xlsx")
	temp := filepath.Join(dir, "temporary.partial")
	if os.WriteFile(existing, []byte("old"), 0600) != nil || os.WriteFile(temp, []byte("new"), 0600) != nil {
		t.Fatal("fixture")
	}
	if !j.publish(temp) || j.filename != "SAP-test (1).xlsx" {
		t.Fatal(j.filename)
	}
	for path, want := range map[string]string{existing: "old", filepath.Join(dir, j.filename): "new"} {
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Fatal(err, string(b))
		}
	}
}

type brokenExportZip struct{ *zip.Writer }

func (brokenExportZip) Create(string) (io.Writer, error) {
	return nil, errors.New("private-write-error")
}

func TestExportFailureStatus(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		setup      func(*exportJob, *fixture)
	}{
		{"restore-grid", "RESTORE_FAILED", func(_ *exportJob, g *fixture) { g.ignoreRestore = true }},
		{"restore-classic", "RESTORE_FAILED", func(_ *exportJob, g *fixture) { g.ignoreRestore = true }},
		{"blocked", "SCROLL_FAILED", func(_ *exportJob, g *fixture) { g.blocked = true }},
		{"partial", "PARTIAL_READ", func(_ *exportJob, g *fixture) { g.bad = 11 }},
		{"changed", "TABLE_CHANGED", func(_ *exportJob, g *fixture) { g.rows++ }},
		{"screen", "EXPORT_SCREEN", func(j *exportJob, _ *fixture) { j.screen = "different" }},
		{"write", "EXPORT_WRITE", func(j *exportJob, _ *fixture) {
			j.book.SetZipWriter(func(w io.Writer) excelize.ZipWriter { return brokenExportZip{zip.NewWriter(w)} })
		}},
		{"publish", "EXPORT_PUBLISH", func(j *exportJob, _ *fixture) { j.id = "invalid*name" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			dir := t.TempDir()
			if err := os.MkdirAll(Home(), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(Home(), "export-dir"), []byte(dir), 0600); err != nil {
				t.Fatal(err)
			}
			c, g := tableController(t)
			g.classic = tc.name == "restore-classic"
			c.confirm = func(string) bool { return true }
			args, _ := json.Marshal(Result{"table_id": "grid"})
			if r := c.secure(Request{"sap_export_excel", args}); r["state"] != "running" {
				t.Fatal(r)
			}
			tc.setup(c.job, g)
			c.advance()
			c.advance()
			if tc.name == "partial" && g.top != 0 {
				t.Fatal("failed read did not restore position")
			}
			if strings.HasPrefix(tc.name, "restore-") && g.top == 0 {
				t.Fatal("restore fault not exercised")
			}
			args, _ = json.Marshal(Result{"job_id": c.job.id})
			for _, tool := range []string{"sap_get_export_status", "sap_cancel_export"} {
				r := c.secure(Request{tool, args})
				b, _ := json.Marshal(r)
				if r["ok"] != true || r["state"] != "failed" || r["failure_code"] != tc.code || r["file_name"] != nil || strings.Contains(string(b), "private") || r["data"] != nil {
					t.Fatal(r)
				}
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal(files, err)
			}
			logs, err := filepath.Glob(filepath.Join(Home(), "audit", "*.jsonl"))
			if err != nil || len(logs) == 0 {
				t.Fatal("missing audit", err)
			}
			failures := 0
			for _, path := range logs {
				content, err := os.ReadFile(path)
				if err != nil || strings.Contains(string(content), "private-write-error") {
					t.Fatal("audit read or privacy", err)
				}
				for _, line := range strings.Split(strings.TrimSpace(string(content)), "\n") {
					var event auditEvent
					if err := json.Unmarshal([]byte(line), &event); err != nil {
						t.Fatal(err)
					}
					if event.Tool == "export_failed" {
						failures++
						if event.OK || event.Code != tc.code || event.Rows != c.job.rows {
							t.Fatal(event)
						}
					}
				}
			}
			if failures != 1 {
				t.Fatal("terminal audit count", failures)
			}
			if c.job.book != nil || c.job.stream != nil {
				t.Fatal("workbook retained")
			}
		})
	}
}
