package sap

import (
	"encoding/json"
	"golang.org/x/text/unicode/norm"
	"sort"
	"strings"
	"time"
	"unicode"
)

const controlLimit = 250

func controlParams(search bool) Result {
	size := property("integer", "每页候选数，最多 250", controlLimit)
	size["minimum"] = 1
	size["maximum"] = controlLimit
	p := Result{"page_size": size, "offset": property("integer", "同一画面内从零开始，续页使用 next_offset", 0)}
	if search {
		p["query"] = str("中文标签、控件名、路径或类型，最多 512 个 UTF-8 字节")
	}
	return p
}
func normalizedControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == ':' || r == '&' {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKC.String(s))
}
func selectionField(typ string) bool {
	switch typ {
	case "GuiTextField", "GuiCTextField", "GuiCheckBox", "GuiComboBox", "GuiRadioButton":
		return true
	}
	return false
}

// Compare only control metadata and explicitly associated captions locally.
// Never inspect a field value or a free-standing label to rank a candidate.
func controlRank(n node, id, typ, q, normalized string) int {
	best := 3
	compare := func(s string) {
		if s == q {
			best = 0
			return
		}
		v := normalizedControl(s)
		if v == normalized {
			best = min(best, 1)
		} else if strings.Contains(v, normalized) {
			best = min(best, 2)
		}
	}
	compare(id)
	compare(typ)
	if best == 0 {
		return best
	}
	compare(text(n, "Name"))
	if selectionField(typ) {
		if label, e := obj(n, get, "LeftLabel"); e == nil {
			if text(label, "Type") == "GuiLabel" {
				compare(text(label, "Text"))
			}
			label.release()
		}
	}
	switch typ {
	case "GuiButton", "GuiTab", "GuiCheckBox", "GuiRadioButton":
		compare(text(n, "Text"))
	}
	return best
}
func inspectTree(root node, mode, q string) Result {
	return controlPage(root, mode, q, 0, controlLimit)
}
func controlPage(root node, mode, q string, offset, size int) Result {
	if size == 0 {
		size = controlLimit
	}
	type candidate struct {
		rank int
		row  Result
	}
	var matches []candidate
	seen := 0
	cut := false
	deadline := time.Now().Add(8 * time.Second)
	normalized := normalizedControl(q)
	exhausted := func() bool { return seen >= 800 || time.Now().After(deadline) }
	var walk func(node, int)
	walk = func(n node, d int) {
		if exhausted() {
			cut = true
			return
		}
		seen++
		id, typ := text(n, "Id"), text(n, "Type")
		if typ == "GuiPasswordField" {
			return
		}
		if i := strings.Index(id, "wnd["); i >= 0 {
			id = id[i:]
		}
		table := typ == "GuiTableControl" || typ == "GuiGridView" || typ == "GuiShell" && text(n, "SubType") == "GridView"
		show := id != ""
		rank := 0
		switch mode {
		case "sap_list_tables":
			show = show && table
		case "sap_get_selection_screen":
			show = show && selectionField(typ)
		case "sap_find_control":
			rank = controlRank(n, id, typ, q, normalized)
			show = show && rank < 3
		}
		if len(id)+len(typ) > 4096 {
			cut = true
			show = false
		}
		if show {
			row := Result{"id": id, "type": typ, "depth": d}
			if mode == "sap_find_control" {
				row["match_kind"] = []string{"exact", "normalized", "partial"}[rank]
			}
			if selectionField(typ) {
				if raw, e := scalar(n, get, "Required"); e == nil {
					if v, ok := raw.(bool); ok {
						row["required"] = v
					}
				}
				upper := strings.ToUpper(id)
				if strings.HasSuffix(upper, "-LOW") {
					row["range_role"] = "low"
				} else if strings.HasSuffix(upper, "-HIGH") {
					row["range_role"] = "high"
				}
			}
			matches = append(matches, candidate{rank, row})
		}
		if table {
			return
		}
		if d >= 16 {
			cut = true
			return
		}
		list, count, e := collection(n, "Children")
		if e != nil {
			return
		}
		defer list.release()
		for i := 0; i < count; i++ {
			if exhausted() {
				cut = true
				break
			}
			child, e := item(list, i)
			if e != nil {
				cut = true
				seen++
				continue
			}
			walk(child, d+1)
			child.release()
		}
	}
	walk(root, 0)
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].rank < matches[j].rank })
	rows := []Result{}
	used := 0
	start := min(offset, len(matches))
	for _, m := range matches[start:] {
		b, _ := json.Marshal(m.row)
		if len(rows) >= size || used+len(b) > 128<<10 {
			break
		}
		used += len(b)
		rows = append(rows, m.row)
	}
	next := start + len(rows)
	more := next < len(matches)
	result := Result{"controls": rows, "count": len(rows), "truncated": cut || more, "has_more": more, "scan_incomplete": cut}
	if more {
		result["next_offset"] = next
	}
	return Success(result)
}
