package sap

import (
	"fmt"
	"github.com/xuri/excelize/v2"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLargeWorkbook(t *testing.T) {
	if os.Getenv("SAP_TEST_LARGE") != "1" {
		t.Skip("set SAP_TEST_LARGE=1 to exercise streaming")
	}
	for _, total := range []int{0, 100, 2094, 10000, 100000, 500000, sheetRows + 2} {
		for _, classic := range []bool{false, true} {
			t.Run(fmt.Sprintf("rows_%d_classic_%t", total, classic), func(t *testing.T) {
				t.Setenv("LOCALAPPDATA", t.TempDir())
				dir := t.TempDir()
				if err := os.MkdirAll(Home(), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(Home(), "export-dir"), []byte(dir), 0600); err != nil {
					t.Fatal(err)
				}
				c, g := tableController(t)
				g.rows = total
				g.classic = classic
				g.height = 35
				g.values = map[int]string{sheetRows - 2: "00001234567890123456", sheetRows - 1: "1,234.50-", sheetRows: "15/12/2026", sheetRows + 1: "=1+1"}
				c.confirm = func(string) bool { return true }
				runtime.GC()
				var m runtime.MemStats
				var peak uint64
				start := time.Now()
				r := c.secure(Request{"sap_export_excel", []byte(`{"table_id":"grid"}`)})
				if r["state"] != "running" {
					t.Fatal(r)
				}
				for i := 0; i < total/128+2 && c.job.state == "running"; i++ {
					c.advance()
					if i%64 == 0 || c.job.state != "running" {
						runtime.ReadMemStats(&m)
						peak = max(peak, m.HeapAlloc)
					}
				}
				if c.job.state != "completed" || c.job.rows != total || g.top != 0 {
					t.Fatal(c.job.state, c.job.rows, g.top)
				}
				t.Logf("export=%v sampled heap=%.2f MiB", time.Since(start), float64(peak)/(1<<20))
				if total > sheetRows {
					checkWithOpenpyxl(t, filepath.Join(dir, c.job.filename), g.values)
				}
				f, e := excelize.OpenFile(filepath.Join(dir, c.job.id+".xlsx"))
				if e != nil {
					t.Fatal(e)
				}
				defer f.Close()
				sheets := f.GetSheetList()
				if len(sheets) != max(1, (total+sheetRows-1)/sheetRows) {
					t.Fatal(sheets)
				}
				count := 0
				for _, sheet := range sheets {
					it, e := f.Rows(sheet)
					if e != nil {
						t.Fatal(e)
					}
					defer it.Close()
					if !it.Next() {
						t.Fatal("missing header")
					}
					h, err := it.Columns()
					first, second := "MATNR", "CHECK"
					if classic {
						second = "MATNR__2"
						if total == 0 {
							first, second = "col_0", "col_1"
						}
					}
					if err != nil || len(h) != 2 || h[0] != first || h[1] != second {
						t.Fatal(h, err)
					}
					before := count
					for it.Next() {
						cells, e := it.Columns()
						if e != nil {
							t.Fatal(e)
						}
						expected := fmt.Sprintf("%06d", count)
						if classic && count == 3 {
							expected = ""
						}
						if value, ok := g.values[count]; ok {
							expected = value
						}
						if classic && (len(cells) != 2 || cells[1] != "false") {
							t.Fatal(count, cells)
						}
						if len(cells) == 0 || cells[0] != expected {
							t.Fatalf("row %d: %v", count, cells)
						}
						count++
					}
					if it.Error() != nil || count-before != min(sheetRows, total-before) {
						t.Fatal(it.Error(), count)
					}
				}
				if count != total {
					t.Fatal(count)
				}
				t.Log("round trip", time.Since(start))
			})
		}
	}
}
