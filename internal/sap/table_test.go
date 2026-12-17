package sap

import (
	"encoding/json"
	"fmt"
	"github.com/go-ole/go-ole"
	"testing"
)

type fake func(int16, string, ...any) (any, error)

func (f fake) invoke(m int16, k string, a ...any) (any, error) { return f(m, k, a...) }
func (f fake) release()                                        {}
func mockProps(p Result) node {
	return fake(func(m int16, k string, a ...any) (any, error) {
		if v, ok := p[k]; ok {
			if m == set {
				p[k] = a[0]
				return nil, nil
			}
			return v, nil
		}
		return nil, ole.NewError(0x80020003)
	})
}
func collectionOf(items ...any) node {
	return fake(func(m int16, k string, a ...any) (any, error) {
		if k == "Count" {
			return len(items), nil
		}
		if k == "Item" || k == "" {
			return items[a[0].(int)], nil
		}
		return nil, ole.NewError(0x80020003)
	})
}

type fixture struct {
	columnOrder                                   []any
	titles, cells                                 map[string]string
	values                                        map[int]string
	formula                                       bool
	rows, height, top, generation, scrolls, reads int
	classic, blocked, ignoreRestore               bool
	bad                                           int
}

func (f *fixture) session() node {
	return fake(func(m int16, k string, a ...any) (any, error) {
		switch k {
		case "FindById":
			return f.grid(), nil
		case "Busy":
			return false, nil
		}
		return nil, ole.NewError(0x80020003)
	})
}
func (f *fixture) move(row int) {
	if f.blocked || (f.ignoreRestore && row == 0 && f.scrolls > 0) {
		return
	}
	f.top = max(0, min(row, f.rows-f.height))
	f.scrolls++
	if f.classic {
		f.generation++
	}
}
func (f *fixture) grid() node {
	generation := f.generation
	return fake(func(m int16, k string, a ...any) (any, error) {
		if generation != f.generation {
			return nil, ole.NewError(0x80010108)
		}
		switch k {
		case "Type":
			if f.classic {
				return "GuiTableControl", nil
			}
			return "GuiShell", nil
		case "SubType":
			return "GridView", nil
		case "RowCount":
			return f.rows, nil
		case "VisibleRowCount":
			return f.height, nil
		case "VerticalScrollbar":
			return fake(func(mode int16, key string, args ...any) (any, error) {
				if mode == set {
					f.move(args[0].(int))
				}
				return f.top, nil
			}), nil
		case "FirstVisibleRow":
			if m == set {
				f.move(a[0].(int))
			}
			return f.top, nil
		case "ColumnCount":
			if f.columnOrder != nil {
				return len(f.columnOrder), nil
			}
			return 2, nil
		case "Columns":
			return collectionOf(mockProps(Result{"Title": "物料"}), mockProps(Result{"Title": "勾选"})), nil
		case "ColumnOrder":
			if f.columnOrder != nil {
				return collectionOf(f.columnOrder...), nil
			}
			return collectionOf("MATNR", "CHECK"), nil
		case "GetDisplayedColumnTitle":
			if f.titles != nil {
				title, ok := f.titles[a[0].(string)]
				if !ok {
					return nil, ole.NewError(0x80020009)
				}
				return title, nil
			}
			return "中文", nil
		case "GetCell":
			r, c := a[0].(int), a[1].(int)
			if r >= f.height || r < 0 {
				return nil, ole.NewError(0x80020009)
			}
			r += f.top
			if r == f.bad && c == 0 {
				return nil, ole.NewError(0x80020009)
			}
			f.reads++
			if c == 1 {
				return mockProps(Result{"Name": "MATNR", "Type": "GuiCheckBox", "Selected": false}), nil
			}
			v := fmt.Sprintf("%06d", r)
			if r == 3 {
				v = ""
			}
			if value, ok := f.values[r]; ok {
				v = value
			}
			return mockProps(Result{"Name": "MATNR", "Type": "GuiTextField", "Text": v}), nil
		case "GetCellValue":
			row := a[0].(int)
			if row < f.top || row >= f.top+f.height || row == f.bad {
				return nil, ole.NewError(0x80020009)
			}
			f.reads++
			if f.formula && row == 2 {
				return "=1+1", nil
			}
			if f.cells != nil {
				return f.cells[a[1].(string)], nil
			}
			if a[1] == "CHECK" {
				return "", nil
			}
			if value, ok := f.values[row]; ok {
				return value, nil
			}
			return fmt.Sprintf("%06d", row), nil
		}
		return nil, ole.NewError(0x80020003)
	})
}
func tableArgs(t *testing.T, options Result) args {
	t.Helper()
	options["table_id"] = "wnd[0]/usr/grid"
	b, _ := json.Marshal(options)
	a, e := parse(Request{"sap_read_table", b})
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func TestLongTable(t *testing.T) {
	for _, classic := range []bool{false, true} {
		f := &fixture{classic: classic, rows: 10007, height: 17, top: 20, bad: -1}
		cursor := 0
		for cursor < f.rows {
			r, e := readTable(f.session(), tableArgs(t, Result{"start_row": cursor}))
			if e != nil {
				t.Fatal(e)
			}
			if f.top != 20 || r["rows_returned"] != min(1000, f.rows-cursor) {
				t.Fatal("restore or count", f.top, r["rows_returned"])
			}
			for _, line := range r["data"].([]Result) {
				if line["_absolute_row_index"] != cursor {
					t.Fatal("absolute index mismatch")
				}
				expected := fmt.Sprintf("%06d", cursor)
				if classic && cursor == 3 {
					expected = ""
				}
				if line["MATNR"] != expected {
					t.Fatal("lost row", classic, cursor, line)
				}
				if classic && line["MATNR__2"] != false {
					t.Fatal("false or duplicate column lost")
				}
				cursor++
			}
			if cursor < f.rows && r["next_start_row"] != cursor {
				t.Fatal("cursor mismatch")
			}
			if cursor == f.rows && (r["next_start_row"] != nil || r["has_more"] != false) {
				t.Fatal("unexpected next page")
			}
		}
		if f.scrolls < 500 {
			t.Fatal("insufficient page coverage")
		}
	}
}
func TestTableOptions(t *testing.T) {
	for _, classic := range []bool{true, false} {
		f := &fixture{classic: classic, rows: 12, height: 5, bad: -1}
		r, e := readTable(f.session(), tableArgs(t, Result{"columns_only": true}))
		if e != nil || r["data"] != nil || f.scrolls > 0 || r["total_rows"] != 12 {
			t.Fatal(r, e)
		}
		r, e = readTable(f.session(), tableArgs(t, Result{"max_rows": 3, "start_row": 9, "columns": []string{"MATNR"}}))
		if e != nil || len(r["data"].([]Result)[0]) != 2 || r["data"].([]Result)[2]["MATNR"] != "000011" {
			t.Fatal(r, e)
		}
		_, e = readTable(f.session(), tableArgs(t, Result{"columns": []string{"NO"}}))
		if e == nil {
			t.Fatal("missing column")
		}
		f.blocked = true
		r, e = readTable(f.session(), tableArgs(t, Result{}))
		if e == nil || r["partial"] != true || r["rows_returned"] != 5 {
			t.Fatal("unreported scroll failure", r, e)
		}
		f.blocked = false
		f.bad = 6
		r, e = readTable(f.session(), tableArgs(t, Result{}))
		if e == nil || r["cell_error_count"] == nil || r["rows_returned"] != 12 {
			t.Fatal("unreported cell failure", r, e)
		}
		f.rows = 0
		r, e = readTable(f.session(), tableArgs(t, Result{"start_row": 2147483647, "max_rows": 2147483647}))
		if e != nil || r["rows_returned"] != 0 {
			t.Fatal(r, e)
		}
	}
}
