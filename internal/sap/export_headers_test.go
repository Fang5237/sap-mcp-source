package sap

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func readExportCells(t *testing.T, path, sheet string, want map[string]string) {
	t.Helper()
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for cell, value := range want {
		if got, e := f.GetCellValue(sheet, cell); e != nil || got != value {
			t.Errorf("%s!%s = %q, want %q (%v)", sheet, cell, got, value, e)
		}
		if formula, e := f.GetCellFormula(sheet, cell); e != nil || formula != "" {
			t.Errorf("unexpected formula %s %q %v", cell, formula, e)
		}
	}
}

func TestExportOriginalHeaders(t *testing.T) {
	c, g, dir := sampleController(t)
	g.rows = 1
	g.columnOrder = []any{"VBELN", "POSNR", "VGBEL", "AUART_T", "DATE"}
	g.titles = map[string]string{"VBELN": "单号", "POSNR": " Item ", "VGBEL": "单号", "AUART_T": "=类型 & <订单>\nType", "DATE": "日期"}
	g.cells = map[string]string{"VBELN": "0000001234", "POSNR": "0010", "VGBEL": "123456789012345678", "AUART_T": "标准订单", "DATE": "2025-01-01"}
	run := func(cols []string) string {
		t.Helper()
		payload, _ := json.Marshal(Result{"table_id": "grid", "columns": cols})
		r := c.secure(Request{"sap_export_excel", payload})
		if r["state"] != "running" {
			t.Fatal(r)
		}
		c.advance()
		if c.job.state != "completed" {
			t.Fatal(c.job.failureCode)
		}
		return filepath.Join(dir, c.job.filename)
	}
	cols := []string{"VBELN", "POSNR", "VGBEL", "AUART_T", "DATE"}
	original := run(cols)
	readExportCells(t, original, "Sheet1", map[string]string{"A1": "单号", "B1": " Item ", "C1": "单号", "D1": "=类型 & <订单>\nType", "E1": "日期", "A2": "0000001234", "B2": "0010", "C2": "123456789012345678", "D2": "标准订单", "E2": "2025-01-01"})
	checkWithOpenpyxl(t, original, map[string]any{"rows": [][]string{{"单号", " Item ", "单号", "=类型 & <订单>\nType", "日期"}, {"0000001234", "0010", "123456789012345678", "标准订单", "2025-01-01"}}})
	g.titles["VBELN"] = "交货单号"
	updated := run(cols)
	if updated == original {
		t.Fatal("reused obsolete headers")
	}
	readExportCells(t, updated, "Sheet1", map[string]string{"A1": "交货单号"})
	readExportCells(t, original, "Sheet1", map[string]string{"A1": "单号"})
	readExportCells(t, run([]string{"VGBEL", "VBELN"}), "Sheet1", map[string]string{"A1": "单号", "B1": "交货单号", "A2": "123456789012345678", "B2": "0000001234", "C1": ""})
	g.titles = map[string]string{"VBELN": "", "POSNR": " \t　", "VGBEL": strings.Repeat("界", 32768), "DATE": "Date"}
	readExportCells(t, run(cols), "Sheet1", map[string]string{"A1": "VBELN", "B1": "POSNR", "C1": "VGBEL", "D1": "AUART_T", "E1": "Date"})
}

func TestExportEmptyAndClassicHeaders(t *testing.T) {
	for _, classic := range []bool{false, true} {
		for _, rows := range []int{0, 1} {
			c, dir := exportSamples(t, classic, []string{"001"}[:rows])
			if c.job.state != "completed" {
				t.Fatal(c.job.failureCode)
			}
			want := map[string]string{"A1": "中文", "B1": "中文", "A2": ""}
			if classic {
				want["A1"], want["B1"] = "物料", "勾选"
			}
			if rows == 1 {
				want["A2"] = "001"
				if classic {
					want["B2"] = "false"
				}
			}
			readExportCells(t, filepath.Join(dir, c.job.filename), "Sheet1", want)
		}
	}
}

func TestExportSplitHeaders(t *testing.T) {
	j := exportJob{book: excelize.NewFile(), limit: sheetRows + 1, args: args{columns: []string{"A", "B"}}, metadata: []Result{{"name": "A", "title": "数量"}, {"name": "B", "title": "数量"}}}
	defer j.book.Close()
	if !j.newSheet() {
		t.Fatal("first sheet")
	}
	j.rows = sheetRows
	if !j.newSheet() || j.stream.Flush() != nil {
		t.Fatal("second sheet")
	}
	path := filepath.Join(t.TempDir(), "split.xlsx")
	if err := j.book.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	for _, sheet := range []string{"Sheet1", "Sheet2"} {
		readExportCells(t, path, sheet, map[string]string{"A1": "数量", "B1": "数量"})
	}
	if headerWidth("短行\n一二三四五六七八九十") != 23 {
		t.Fatal("Chinese display width")
	}
}
