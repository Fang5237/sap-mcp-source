package sap

import (
	"encoding/json"
	"fmt"
	"time"
)

type column struct {
	index              int
	key, source, title string
}
type tableReader struct {
	session, grid node
	id            string
	classic       bool
	total         int
}

func (t *tableReader) columns() ([]column, error) {
	var cols []column
	if t.classic {
		list, size, e := collection(t.grid, "Columns")
		if e != nil {
			return nil, e
		}
		defer list.release()
		for i := 0; i < size; i++ {
			c := column{index: i}
			entry, e := item(list, i)
			if e == nil {
				c.title = text(entry, "Title")
				entry.release()
			}
			if t.total > 0 {
				cell, e := obj(t.grid, call, "GetCell", 0, i)
				if e == nil {
					c.source = text(cell, "Name")
					cell.release()
				}
			}

			if c.source == "" {
				c.source = fmt.Sprintf("col_%d", i)
			}
			cols = append(cols, c)
		}
	} else {
		size, e := number(t.grid, "ColumnCount")
		if e != nil {
			return nil, e
		}
		order, e := obj(t.grid, get, "ColumnOrder")
		if e != nil {
			return nil, e
		}
		defer order.release()
		for i := 0; i < size; i++ {
			v, e := scalar(order, get|call, "Item", i)
			if missing(e) {
				v, e = scalar(order, get|call, "", i)
			}
			if e != nil {
				return nil, e
			}
			name, ok := v.(string)
			if !ok || name == "" {
				return nil, fail("COLUMN_NAME", "无法读取列技术名。")
			}
			title, _ := scalar(t.grid, call, "GetDisplayedColumnTitle", name)
			label, _ := title.(string)
			if label == "" {
				label = name
			}
			cols = append(cols, column{index: i, source: name, title: label})
		}
	}
	if len(cols) == 0 && t.total > 0 {
		return nil, fail("NO_COLUMNS", "表格非空但没有可读取的列。")
	}
	used := map[string]bool{"_absolute_row_index": true}
	for i := range cols {
		base := cols[i].source
		name := base
		for n := 2; used[name]; n++ {
			name = fmt.Sprintf("%s__%d", base, n)
		}
		cols[i].key = name
		used[name] = true
	}
	return cols, nil
}

func choose(cols []column, keys []string) ([]column, error) {
	if len(keys) == 0 {
		return cols, nil
	}
	available := map[string]column{}
	for _, c := range cols {
		available[c.key] = c
	}
	var out []column
	for _, k := range keys {
		c, ok := available[k]
		if !ok {
			return nil, invalid("列名不存在或重复。请用 columns_only 获取有效列名。")
		}
		out = append(out, c)
		delete(available, k)
	}
	return out, nil
}
func (t *tableReader) position() (int, error) {
	if !t.classic {
		return number(t.grid, "FirstVisibleRow")
	}
	bar, e := obj(t.grid, get, "VerticalScrollbar")
	if e != nil {
		return 0, e
	}
	defer bar.release()
	return number(bar, "Position")
}
func (t *tableReader) scroll(row int) error {
	if !t.classic {
		return do(t.grid, set, "FirstVisibleRow", row)
	}
	bar, e := obj(t.grid, get, "VerticalScrollbar")
	if e != nil {
		return e
	}
	e = do(bar, set, "Position", row)
	bar.release()
	if e != nil {
		return e
	}
	if e = ready(t.session, 8*time.Second); e != nil {
		return e
	}
	// TableControl objects can become invalid on every round trip.
	fresh, e := find(t.session, t.id)
	if e != nil {
		return e
	}
	t.grid.release()
	t.grid = fresh
	return nil
}
func (t *tableReader) cell(row, first int, c column) (any, error) {
	if !t.classic {
		return scalar(t.grid, call, "GetCellValue", row, c.source)
	}
	cell, e := obj(t.grid, call, "GetCell", row-first, c.index)
	if e != nil {
		return nil, e
	}
	defer cell.release()
	typ, e := scalar(cell, get, "Type")
	if e != nil {
		return nil, e
	}
	switch typ {
	case "GuiCheckBox", "GuiRadioButton":
		return scalar(cell, get, "Selected")
	case "GuiComboBox":
		return scalar(cell, get, "Key")
	case "GuiPasswordField":
		return nil, fail("SENSITIVE_FIELD", "无法读取密码字段。")
	default:
		return scalar(cell, get, "Text")
	}
}

func readTable(s node, a args) (Result, error) {
	id := a.s("table_id")
	grid, e := find(s, id)
	if e != nil {
		return nil, e
	}
	t := tableReader{session: s, id: id, grid: grid}
	defer func() { t.grid.release() }()
	typ := text(grid, "Type")
	t.classic = typ == "GuiTableControl"
	if !t.classic {
		if typ != "GuiGridView" && !(typ == "GuiShell" && text(grid, "SubType") == "GridView") {
			return nil, invalid("此控件不是 ALV Grid 或 GuiTableControl。")
		}
		typ = "GuiGridView"
	}
	t.total, e = number(grid, "RowCount")
	if e != nil {
		return nil, e
	}
	if t.total < 0 {
		return nil, fail("ROW_COUNT", "SAP 未返回有效的行数。")
	}
	all, e := t.columns()
	if e != nil {
		return nil, e
	}
	cols, e := choose(all, a.columns)
	if e != nil {
		return nil, e
	}
	names := []string{}
	meta := []Result{}
	for _, c := range cols {
		names = append(names, c.key)
		meta = append(meta, Result{"name": c.key, "title": c.title, "index": c.index, "source": c.source})
	}
	r := Result{"table_id": id, "table_type": typ, "columns": names, "column_info": meta, "total_rows": t.total}
	if a.columnsOnly {
		return r, nil
	}
	data := []Result{}
	start := min(a.i("start_row"), t.total)
	end := start + min(a.i("max_rows"), t.total-start)
	errors := []Result{}
	errorCount := 0
	finish := func(e error) (Result, error) {
		r["start_row"] = start
		r["data"] = data
		r["rows_returned"] = len(data)
		next := start + len(data)
		r["has_more"] = next < t.total
		r["next_start_row"] = nil
		if next < t.total && a.i("max_rows") > 0 {
			r["next_start_row"] = next
		}
		if errorCount > 0 {
			r["cell_errors"] = errors
			r["cell_error_count"] = errorCount
			if e == nil {
				e = fail("PARTIAL_READ", "部分单元格读取失败，空值不能视为原始数据。")
			}
		}
		if e != nil {
			r["partial"] = true
		}
		return r, e
	}
	if end <= start {
		return finish(nil)
	}
	original, e := t.position()
	if e != nil {
		return finish(e)
	}
	moved := false
	defer func() {
		if moved {
			err := t.scroll(original)
			restored := -1
			if err == nil {
				restored, err = t.position()
			}
			if err != nil || restored != original {
				r["restore_warning"] = "原滚动位置未能恢复。"
			}
		}
	}()
	size := 0
	for row := start; row < end; {
		top, e := t.position()
		if e != nil {
			return finish(e)
		}
		height, e := number(t.grid, "VisibleRowCount")
		if e != nil {
			return finish(e)
		}
		if height <= 0 {
			return finish(fail("TABLE_HIDDEN", "当前表格未显示可见行。"))
		}
		if row < top || row-top >= height {
			moved = true
			if e = t.scroll(row); e != nil {
				return finish(e)
			}
			top, e = t.position()
			if e != nil {
				return finish(e)
			}
			height, e = number(t.grid, "VisibleRowCount")
			if e != nil {
				return finish(e)
			}
			count, e := number(t.grid, "RowCount")
			if e != nil {
				return finish(e)
			}
			if count != t.total {
				return finish(fail("TABLE_CHANGED", "翻页过程中总行数发生变化，请重新读取。"))
			}
			if top > row || row-top >= height {
				return finish(fail("SCROLL_FAILED", "未能将目标行滚动到可见区域，已停止读取。"))
			}
		}
		limit := row + min(end-row, height-(row-top))
		for ; row < limit; row++ {
			line := Result{"_absolute_row_index": row}
			for _, c := range cols {
				v, e := t.cell(row, top, c)
				if e != nil {
					if disconnected(e) || transient(e) {
						return finish(e)
					}
					errorCount++
					if len(errors) < 20 {
						errors = append(errors, Result{"row": row, "column": c.key})
					}
					v = nil
				}
				line[c.key] = v
			}
			b, _ := json.Marshal(line)
			// Bound peak memory in the 32-bit worker and return a resumable cursor.
			if size+len(b) > 8<<20 {
				if len(data) == 0 {
					return finish(fail("ROW_TOO_WIDE", "单行数据过长，请减少 columns 数量。"))
				}
				r["size_limited"] = true
				return finish(nil)
			}
			size += len(b)
			data = append(data, line)
			if row%32 == 0 {
				pump()
			}
		}
	}
	return finish(nil)
}
