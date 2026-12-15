package sap

import (
	"fmt"
	"github.com/xuri/excelize/v2"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLargeWorkbook(t *testing.T) {
	if os.Getenv("SAP_TEST_LARGE") != "1" {
		t.Skip("set SAP_TEST_LARGE=1 to exercise streaming")
	}
	const total = 100000
	for _, classic := range []bool{false, true} {
		t.Run(fmt.Sprintf("classic_%t", classic), func(t *testing.T) {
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
			c.confirm = func(string) bool { return true }
			start := time.Now()
			r := c.secure(Request{"sap_export_excel", []byte(`{"table_id":"grid"}`)})
			if r["state"] != "running" {
				t.Fatal(r)
			}
			for i := 0; i < total/128+2 && c.job.state == "running"; i++ {
				c.advance()
			}
			if c.job.state != "completed" || c.job.rows != total || g.top != 0 {
				t.Fatal(c.job.state, c.job.rows, g.top)
			}
			t.Log("export", time.Since(start))
			f, e := excelize.OpenFile(filepath.Join(dir, c.job.id+".xlsx"))
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			it, e := f.Rows("Sheet1")
			if e != nil {
				t.Fatal(e)
			}
			defer it.Close()
			count := -1
			for it.Next() {
				cells, e := it.Columns()
				if e != nil {
					t.Fatal(e)
				}
				expected := fmt.Sprintf("%06d", count)
				if classic && count == 3 {
					expected = ""
				}
				if count >= 0 && classic && (len(cells) != 2 || cells[1] != "false") {
					t.Fatal(count, cells)
				}
				if count >= 0 && (len(cells) == 0 || cells[0] != expected) {
					t.Fatalf("row %d: %v", count, cells)
				}
				count++
			}
			if it.Error() != nil || count != total {
				t.Fatal(it.Error(), count)
			}
		})
	}
}
