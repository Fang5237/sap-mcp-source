package sap

import (
	"crypto/rand"
	"fmt"
	"github.com/xuri/excelize/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type exportJob struct {
	id, state, dir, screen string
	args                   args
	total, limit, rows     int
	book                   *excelize.File
	stream                 *excelize.StreamWriter
}

func (j *exportJob) close(state string) {
	if j == nil || j.state != "running" {
		return
	}
	j.state = state
	if j.book != nil {
		j.book.Close()
		j.book = nil
		j.stream = nil
	}
	audit("export_"+state, Result{"ok": state == "completed"})
}
func (c *controller) jobStatus(id string, cancel bool) Result {
	j := c.job
	if j == nil || j.id != id {
		return Failure("UNKNOWN_JOB", "找不到任务")
	}
	if cancel {
		j.close("cancelled")
	}
	r := Result{"job_id": id, "state": j.state, "rows": j.rows, "total_rows": j.limit}
	if j.state == "completed" {
		r["file_name"] = j.id + ".xlsx"
	}
	return Success(r)
}
func (c *controller) startExport(a args) Result {
	dir := ExportDir()
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, "\\\\") {
		return Failure("EXPORT_DIR", "请设置本地目录")
	}
	a.columnsOnly = true
	r, e := readTable(c.binding.sess, a)
	if e != nil {
		return failure(e)
	}
	total := r["total_rows"].(int)
	limit := min(total-a.i("start_row"), a.i("max_rows"))
	cols := r["columns"].([]string)
	if limit < 1 || limit > 1048575 || len(cols) < 1 || len(cols) > 16384 {
		return Failure("EXPORT_RANGE", "请缩小范围")
	}
	before, e := c.fingerprint()
	if e != nil {
		return failure(e)
	}
	selection := fmt.Sprintf("%q", cols)
	if len(a.columns) == 0 {
		selection = fmt.Sprintf("全部 %d 列", len(cols))
	}
	if d := c.authorize("sap_export_excel", fmt.Sprintf("仅导出至本机 %q，表格 %q，从第 %d 行开始（从 0 计），共 %d 行，列 %s。请确认目录未共享。", dir, a.s("table_id"), a.i("start_row"), limit, selection)); d != nil {
		return d
	}
	if ExportDir() != dir || os.MkdirAll(dir, 0700) != nil || !LocalDirectory(dir) {
		return Failure("EXPORT_DIR", "目录不可用")
	}
	a.columnsOnly = false
	a.columns = cols
	j := &exportJob{id: "SAP-" + rand.Text(), state: "running", args: a, total: total, limit: limit, dir: dir, screen: before, book: excelize.NewFile()}
	c.job = j
	j.stream, e = j.book.NewStreamWriter("Sheet1")
	header := make([]any, len(cols))
	for i, k := range cols {
		header[i] = k
	}
	if e != nil || j.stream.SetRow("A1", header) != nil {
		j.close("failed")
		return Failure("EXPORT_FAILED", "创建失败")
	}
	return c.jobStatus(j.id, false)
}

// Each page runs on the COM apartment thread. Other calls can cancel between pages.
func (c *controller) advance() {
	j := c.job
	if j == nil || j.state != "running" {
		return
	}
	if !c.page(j) {
		j.close("failed")
	}
}
func (c *controller) page(j *exportJob) bool {
	fp, e := c.fingerprint()
	if e != nil || fp != j.screen {
		return false
	}
	a := j.args
	a.integers["max_rows"] = min(128, j.limit-j.rows)
	r, e := readTable(c.binding.sess, a)
	if e != nil || r["total_rows"] != j.total || r["restore_warning"] != nil || r["cell_error_count"] != nil && r["cell_error_count"] != 0 || !slices.Equal(r["columns"].([]string), a.columns) {
		return false
	}
	data := r["data"].([]Result)
	if len(data) == 0 {
		return false
	}
	for _, row := range data {
		line := make([]any, len(a.columns))
		for i, k := range a.columns {
			v := row[k]
			if v == nil {
				return false
			}
			s := fmt.Sprint(v)
			if len([]rune(s)) > 32767 {
				return false
			}
			line[i] = s
		}
		if j.stream.SetRow(fmt.Sprintf("A%d", j.rows+2), line) != nil {
			return false
		}
		j.rows++
		a.integers["start_row"]++
	}
	if j.rows < j.limit {
		return true
	}
	fp, e = c.fingerprint()
	if e != nil || fp != j.screen || j.stream.Flush() != nil {
		return false
	}
	if !LocalDirectory(j.dir) {
		return false
	}
	f, e := os.CreateTemp(j.dir, ".sap-*.partial")
	if e != nil {
		return false
	}
	defer os.Remove(f.Name())
	e = j.book.Write(f)
	if f.Close() != nil || e != nil {
		return false
	}
	if os.Rename(f.Name(), filepath.Join(j.dir, j.id+".xlsx")) != nil {
		return false
	}
	j.close("completed")
	return true
}
