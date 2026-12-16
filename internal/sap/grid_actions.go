package sap

import (
	"fmt"
	"strconv"
	"strings"
)

func fillMulti(b *binding, t node, a args, valid func() bool) Result {
	bad := Failure("MULTI_UNAVAILABLE", "需要可见空白单值列")
	size, e := number(t, "VisibleRowCount")
	if e != nil || size < len(a.columns) {
		return bad
	}
	cells := []node{}
	defer func() { releaseAll(cells) }()
	for i := range a.columns {
		x, e := obj(t, call, "GetCell", i, a.i("column_index"))
		if e != nil {
			return bad
		}
		cells = append(cells, x)
		typ := text(x, "Type")
		id := text(x, "Id")
		if (typ != "GuiTextField" && typ != "GuiCTextField") || !strings.HasPrefix(id, text(t, "Id")+"/") || !strings.HasSuffix(id, fmt.Sprintf("[%d,%d]", a.i("column_index"), i)) || !strings.Contains(id, "SLOW_I[") {
			return bad
		}
		if v, e := scalar(x, get, "Text"); e != nil || v != "" {
			return bad
		}
	}
	for i, x := range cells {
		v, e := scalar(x, get, "Text")
		if e != nil || v != "" || !valid() {
			bad["partial"] = i > 0
			return bad
		}
		if do(x, set, "Text", a.columns[i]) != nil || text(x, "Text") != a.columns[i] || !valid() {
			bad["partial"] = true
			return bad
		}
	}
	return Success(Result{"matched": true, "count": len(cells)})
}
func gridColumns(x node) ([]column, error) { return (&tableReader{grid: x}).columns() }
func columnExists(x node, key string) bool {
	cols, e := gridColumns(x)
	if e != nil {
		return false
	}
	count := 0
	for _, col := range cols {
		if col.source == key {
			count++
		}
	}
	return count == 1
}
func (c *controller) gridAction(b *binding, x node, n string, a args, before Result, valid func() bool) Result {
	bad := Failure("GRID_UNAVAILABLE", "请核对表格、行列和当前窗口")
	uncertain := Failure("RESULT_UNVERIFIED", "操作后无法核验，请检查 SAP")
	uncertain["partial"] = true
	size, e := number(x, "RowCount")
	if e != nil || size < 0 {
		return bad
	}
	col := a.s("column")
	if n != "sap_select_table_rows" && !columnExists(x, col) {
		return bad
	}
	id := a.s("control_id")
	win := fmt.Sprint(before["active_window"])
	row := a.i("row")
	direction := a.s("direction")
	switch n {
	case "sap_select_table_rows":
		last := -1
		for _, s := range a.columns {
			v, e := strconv.Atoi(s)
			if e != nil || v <= last || v >= size || strconv.Itoa(v) != s {
				return bad
			}
			last = v
		}
		if !valid() {
			return bad
		}
		if do(x, set, "SelectedRows", strings.Join(a.columns, ",")) != nil || !sameRows(text(x, "SelectedRows"), a.columns) || !valid() || do(x, call, "SelectionChanged") != nil {
			return uncertain
		}
	case "sap_select_layout", "sap_open_table_cell":
		if n == "sap_select_layout" {
			if win != "wnd[1]" || size > 500 || !strings.HasPrefix(a.s("table_id"), "wnd[0]/") {
				return bad
			}
			row = -1
			for i := 0; i < size; i++ {
				v, e := scalar(x, call, "GetCellValue", i, col)
				if e != nil {
					return bad
				}
				if v == a.s("layout") {
					if row >= 0 {
						return bad
					}
					row = i
				}
			}
		}
		if row < 0 || row >= size || !valid() {
			return bad
		}
		if do(x, call, "SetCurrentCell", row, col) != nil {
			return uncertain
		}
		r, e := number(x, "CurrentCellRow")
		if e != nil || r != row || text(x, "CurrentCellColumn") != col || !valid() {
			return uncertain
		}
		if n == "sap_select_layout" {
			v, e := scalar(x, call, "GetCellValue", row, col)
			if e != nil || v != a.s("layout") {
				return uncertain
			}
		}
		if do(x, call, "DoubleClickCurrentCell") != nil {
			return uncertain
		}
	case "sap_filter_table", "sap_sort_table":
		button := map[string]string{"asc": "&SORT_ASC", "desc": "&SORT_DSC"}[direction]
		if n == "sap_filter_table" {
			button = "&MB_FILTER"
			if !strings.HasPrefix(a.s("input_id"), "wnd[1]/usr/") {
				return bad
			}
		}
		if !valid() {
			return bad
		}
		if do(x, call, "ClearSelection") != nil || !valid() || do(x, call, "SelectColumn", col) != nil || !valid() || do(x, call, "PressToolbarButton", button) != nil {
			return uncertain
		}
		if n == "sap_filter_table" && !c.applyFilter(b, a) {
			return uncertain
		}
	default:
		return bad
	}
	after, e := c.reportScreen(b)
	if e != nil || statusError(after) {
		return uncertain
	}
	if n == "sap_open_table_cell" {
		if samePage(before, after) || !reached(after, a.s("target_window"), a.s("target_program"), a.i("target_screen")) {
			return uncertain
		}
		return Success(after)
	}
	if n == "sap_select_layout" {
		id = a.s("table_id")
		win = "wnd[0]"
		if after["active_window"] != win || before["transaction"] != after["transaction"] {
			return uncertain
		}
	} else if !samePage(before, after) {
		return uncertain
	}
	y, e := control(b, id, win, "GuiGridView")
	if e != nil {
		return uncertain
	}
	defer y.release()
	switch n {
	case "sap_select_layout":
		cols, e := gridColumns(y)
		if e != nil || len(cols) != len(a.columns) {
			return uncertain
		}
		for i, c := range cols {
			if c.source != a.columns[i] {
				return uncertain
			}
		}
	case "sap_select_table_rows":
		if !sameRows(text(y, "SelectedRows"), a.columns) {
			return uncertain
		}
	case "sap_filter_table":
		v, e := scalar(y, call, "IsColumnFiltered", col)
		if e != nil || v != true {
			return uncertain
		}
		total, e := number(y, "RowCount")
		if e != nil || total < 0 || total > 1000 {
			return uncertain
		}
		for i := 0; i < total; i++ {
			v, e := scalar(y, call, "GetCellValue", i, col)
			if e != nil || v != a.s("filter_value") {
				return uncertain
			}
		}
	case "sap_sort_table":
		v, e := scalar(y, call, "GetColumnSortType", col)
		if e != nil || strings.ToLower(fmt.Sprint(v)) != map[string]string{"asc": "ascending", "desc": "descending"}[direction] {
			return uncertain
		}
	}
	if p, e := c.reportScreen(b); e != nil || !samePage(p, after) {
		return uncertain
	}
	return Success(Result{"matched": true})
}
func sameRows(s string, want []string) bool {
	pos := 0
	for _, part := range strings.Split(s, ",") {
		lo, hi, span := strings.Cut(strings.TrimSpace(part), "-")
		start, e := strconv.Atoi(lo)
		if e != nil || start < 0 {
			return false
		}
		end := start
		if span {
			end, e = strconv.Atoi(hi)
			if e != nil || end < start {
				return false
			}
		}
		for i := start; ; i++ {
			if pos >= len(want) || strconv.Itoa(i) != want[pos] {
				return false
			}
			pos++
			if i == end {
				break
			}
		}
	}
	return pos == len(want)
}
func (c *controller) applyFilter(b *binding, a args) bool {
	p, e := c.reportScreen(b)
	if e != nil || p["active_window"] != "wnd[1]" || p["title"] != a.s("title") {
		return false
	}
	id := a.s("input_id")
	if !strings.Contains(id, "-LOW") {
		return false
	}
	x, e := control(b, id, "wnd[1]", "GuiCTextField")
	if e != nil {
		return false
	}
	defer x.release()
	btn, e := control(b, "wnd[1]/tbar[0]/btn[0]", "wnd[1]", "GuiButton")
	if e != nil {
		return false
	}
	defer btn.release()
	stable := func() bool {
		q, e := c.reportScreen(b)
		return e == nil && samePage(p, q)
	}
	if text(btn, "IconName") != "B_OKAY" || !stable() || do(x, set, "Text", a.s("filter_value")) != nil || text(x, "Text") != a.s("filter_value") {
		return false
	}
	return stable() && do(btn, call, "Press") == nil
}
