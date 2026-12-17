package sap

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func sampleController(t *testing.T) (*controller, *fixture, string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	if err := os.MkdirAll(Home(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Home(), "export-dir"), []byte(dir), 0600); err != nil {
		t.Fatal(err)
	}
	c, g := tableController(t)
	return c, g, dir
}

func exportSamples(t *testing.T, classic bool, samples []string) (*controller, string) {
	t.Helper()
	c, g, dir := sampleController(t)
	g.classic = classic
	g.rows = len(samples)
	g.values = map[int]string{}
	for i, s := range samples {
		g.values[i] = s
	}
	r := c.secure(Request{"sap_export_excel", []byte(`{"table_id":"grid"}`)})
	if r["state"] != "running" {
		t.Fatal(r)
	}
	for i := 0; i <= len(samples)/128+1 && c.job.state == "running"; i++ {
		c.advance()
	}
	if g.top != 0 {
		t.Fatal("scroll not restored")
	}
	return c, dir
}

func TestExportMixedWidths(t *testing.T) {
	c, g, dir := sampleController(t)
	g.rows = 1
	g.titles = map[string]string{} // Missing titles use the technical key for width.
	g.columnOrder = []any{"A", "B", strings.Repeat("C", 20), strings.Repeat("D", 50), "E", "F"}
	if r := c.secure(Request{"sap_export_excel", []byte(`{"table_id":"grid"}`)}); r["state"] != "running" {
		t.Fatal(r)
	}
	c.advance()
	f, err := excelize.OpenFile(filepath.Join(dir, c.job.filename))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for col, want := range map[string]float64{"A": 18, "B": 18, "C": 23, "D": 48, "E": 18, "F": 18} {
		if got, err := f.GetColWidth("Sheet1", col); err != nil || got != want {
			t.Fatal(col, got, err)
		}
	}
}

func TestExportWidth(t *testing.T) {
	for _, width := range []int{257, 16384, 16385} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			c, g, dir := sampleController(t)
			g.rows = 1
			g.columnOrder = make([]any, width)
			g.titles = map[string]string{} // Exercise fallback through XFD.
			for i := range g.columnOrder {
				g.columnOrder[i] = fmt.Sprintf("COL%d", i+1)
			}
			if width == 257 {
				g.values = map[int]string{0: strings.Repeat("a", 32767)}
			}
			result := c.secure(Request{"sap_export_excel", []byte(`{"table_id":"grid"}`)})
			if width == 16385 {
				if result["code"] != "EXPORT_RANGE" || g.reads != 0 {
					t.Fatal(result["code"], g.reads)
				}
			} else {
				if result["state"] != "running" {
					t.Fatal(result["code"])
				}
				c.advance()
				if width == 16384 {
					if c.job.state != "completed" {
						t.Fatal(c.job.state, c.job.failureCode)
					}
					path := filepath.Join(dir, c.job.filename)
					checkWithOpenpyxl(t, path, width)
					f, err := excelize.OpenFile(path)
					if err != nil {
						t.Fatal(err)
					}
					defer f.Close()
					for cell, want := range map[string]string{"A1": "COL1", "XFD1": "COL16384", "XFD2": "000000"} {
						if got, err := f.GetCellValue("Sheet1", cell); err != nil || got != want {
							t.Fatal(cell, got, err)
						}
					}
					return
				}
				if c.job.state != "failed" || c.job.failureCode != "ROW_TOO_WIDE" {
					t.Fatal(c.job.state, c.job.failureCode)
				}
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal("leftover export", err)
			}
		})
	}
}

func checkWithOpenpyxl(t *testing.T, path string, expected any) {
	t.Helper()
	if os.Getenv("SAP_TEST_OPENPYXL") != "1" {
		return
	}
	data, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python", filepath.Join("..", "..", "scripts", "check_export.py"), path)
	cmd.Stdin = strings.NewReader(string(data))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("independent workbook check: %v %.1500s", err, out)
	} else if len(out) > 0 {
		t.Logf("%s", out)
	}
}

func TestExportHeaderLimit(t *testing.T) {
	for _, extra := range []string{"", "x"} {
		book := excelize.NewFile()
		j := exportJob{book: book, args: args{columns: []string{strings.Repeat("𠀀", 16383) + "尾" + extra}}}
		ok := j.newSheet()
		if err := book.Close(); err != nil {
			t.Fatal(err)
		}
		if ok != (extra == "") {
			t.Fatal("unexpected header limit", ok)
		}
	}
}

func TestExportTextFidelity(t *testing.T) {
	for _, classic := range []bool{false, true} {
		t.Run(fmt.Sprintf("classic_%t", classic), func(t *testing.T) {
			values := []string{
				"00001234", "0012345678901234567890", "1,234.50-", "1.234,50-", "-0.00",
				"2026.12.15", "15/12/2026", "CNY", "USD 0.01", "￥1,200.00",
				"  前后空格  ", "A&B <B> 审核", "第一行\n第二行", "=1+1", "+00123",
				"@SUM(A1)", "1E+20", "", "0", "\t制表符\t",
				strings.Repeat("𠀀", 16383) + "尾", strings.Repeat("甲", 32767),
			}
			c, dir := exportSamples(t, classic, values)
			if c.job.state != "completed" {
				t.Fatal(c.job.state, c.job.failureCode)
			}
			checkWithOpenpyxl(t, filepath.Join(dir, c.job.filename), values)
			f, err := excelize.OpenFile(filepath.Join(dir, c.job.filename))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			for i, want := range values {
				cell := fmt.Sprintf("A%d", i+2)
				got, err := f.GetCellValue("Sheet1", cell, excelize.Options{RawCellValue: true})
				if err != nil || got != want {
					t.Errorf("%s length %d want %d err=%v", cell, len(got), len(want), err)
				}
				if formula, err := f.GetCellFormula("Sheet1", cell); err != nil || formula != "" {
					t.Errorf("formula at %s", cell)
				}
				if kind, err := f.GetCellType("Sheet1", cell); err != nil || kind != excelize.CellTypeInlineString {
					t.Errorf("%s type %v err=%v", cell, kind, err)
				}
			}
		})
	}
}

func TestExportRejectsTruncation(t *testing.T) {
	for _, classic := range []bool{false, true} {
		for _, value := range []string{strings.Repeat("𠀀", 16384), strings.Repeat("甲", 32768)} {
			t.Run(fmt.Sprintf("classic_%t_bytes_%d", classic, len(value)), func(t *testing.T) {
				c, dir := exportSamples(t, classic, []string{"private-sample", value})
				result := c.jobStatus(c.job.id, false)
				raw, err := json.Marshal(result)
				if err != nil || result["state"] != "failed" || result["failure_code"] != "CELL_TOO_LONG" || result["file_name"] != nil || strings.Contains(string(raw), "private-sample") {
					t.Fatalf("unexpected terminal state %v code %v", result["state"], result["failure_code"])
				}
				if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
					t.Fatal("leftover export", err)
				}
			})
		}
	}
}
