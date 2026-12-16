package sap

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"time"
)

// Keep the request and data fingerprints in this binding only. In particular,
// never use the screen title, table id or row count alone as a result version.
func exportKey(a args, dir string, revision uint64) [32]byte {
	raw, _ := json.Marshal([]any{dir, revision, a.s("table_id"), a.i("start_row"), a.i("max_rows"), a.columns})
	return sha256.Sum256(raw)
}
func (c *controller) reuseExport(a args, key [32]byte, screen string, total, limit int, cols []string, meta []Result) Result {
	j := c.completed[key]
	if j == nil || j.state != "completed" || !j.record().intact() || j.key != key || j.screen != screen || j.limit != limit || j.total != total || !slices.Equal(cols, j.args.columns) || !reflect.DeepEqual(j.metadata, meta) || time.Since(j.updated) > 10*time.Minute {
		return nil
	}
	// Recheck the exact selected cells. Bound the work so a slow grid falls back
	// to an explicit new export decision within the host timeout.
	deadline := time.Now().Add(2 * time.Minute)
	h := sha256.New()
	enc := json.NewEncoder(h)
	a.columnsOnly = false
	a.columns = cols
	for remaining := limit; remaining > 0; {
		if time.Now().After(deadline) {
			return nil
		}
		if now, e := c.fingerprint(); e != nil || now != screen {
			return Failure("SCREEN_CHANGED", "画面已变化")
		}
		a.integers["max_rows"] = min(128, remaining)
		r, e := readTable(c.binding.sess, a)
		if e != nil || r["restore_warning"] != nil {
			return Failure("EXPORT_VERIFY", "请核对 SAP 表格，不要自动重试")
		}
		if r["total_rows"] != total || !reflect.DeepEqual(r["column_info"], meta) || r["cell_error_count"] != nil && r["cell_error_count"] != 0 {
			return nil
		}
		data, _ := r["data"].([]Result)
		if len(data) == 0 || len(data) > remaining {
			return nil
		}
		for _, row := range data {
			if enc.Encode(row) != nil {
				return nil
			}
		}
		remaining -= len(data)
		a.integers["start_row"] += len(data)
		pump()
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != j.content || ExportDir() != j.dir || time.Since(j.updated) > 10*time.Minute {
		return nil
	}
	now, e := c.fingerprint()
	if e != nil || now != screen {
		return Failure("SCREEN_CHANGED", "画面已改变")
	}
	v := j.record().status()
	if v["state"] != "completed" {
		return nil
	}
	v["reused"] = true
	return v
}
