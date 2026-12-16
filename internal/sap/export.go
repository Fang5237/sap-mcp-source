package sap

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/xuri/excelize/v2"
	"golang.org/x/sys/windows"
	"hash"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

const sheetRows = 1048575

// Excelize truncates longer strings silently, counting supplementary runes twice.
func exceedsCellLimit(s string) bool {
	if len(s) <= excelize.TotalCellChars {
		return false
	}
	units := 0
	for _, r := range s {
		units += utf16.RuneLen(r)
		if units > excelize.TotalCellChars {
			return true
		}
	}
	return false
}

type exportJob struct {
	key                    [32]byte
	guard                  *lease
	checksum, content      string
	hasher                 hash.Hash
	updated                time.Time
	started                time.Time
	session                string
	metadata               []Result
	filename, failureCode  string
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
	j.updated = time.Now()
	if state == "completed" {
		j.checksum = j.record().digest()
	}
	if j.guard != nil {
		if j.record().save() != nil {
			recordAudit(auditEvent{Tool: "history_error", Job: j.id})
			if state == "completed" {
				// A workbook may already exist. Never claim verified delivery or retry.
				state, j.state, j.failureCode = "failed", "failed", "HISTORY_WRITE"
			}
		}
		j.guard.close()
	}
	recordAudit(auditEvent{Job: j.id, State: state, Tool: "export_" + state, Code: j.failureCode, OK: state == "completed", Rows: j.rows, Session: j.session, Duration: time.Since(j.started).Milliseconds()})
}
func (c *controller) jobStatus(id string, cancel bool) Result {
	if j := c.job; j != nil && j.id == id {
		if cancel {
			j.close("cancelled")
		}
		return j.record().status()
	}
	if r, ok := loadRecord(id); ok {
		if cancel && r.State == "running" {
			return Failure("OTHER_WORKER", "请在原客户端取消")
		}
		return r.status()
	}
	return Failure("UNKNOWN_JOB", "找不到任务")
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
	if limit < 0 || a.i("max_rows") < 1 || len(cols) < 1 || len(cols) > excelize.MaxColumns {
		return Failure("EXPORT_RANGE", "请缩小范围")
	}
	before, e := c.fingerprint()
	if e != nil {
		return failure(e)
	}
	key := exportKey(a, dir, c.revision)
	copyArgs := a
	copyArgs.integers = maps.Clone(a.integers)
	if v := c.reuseExport(copyArgs, key, before, total, limit, cols, r["column_info"].([]Result)); v != nil {
		return v
	}
	selection := fmt.Sprintf("%q", cols)
	if len(a.columns) == 0 {
		selection = fmt.Sprintf("全部 %d 列", len(cols))
	}
	warning := ""
	if len(c.completed) > 0 {
		warning = "已有导出记录，本次未确认与旧文件相同。确定重新导出？ "
	}
	if d := c.authorize("sap_export_excel", warning+fmt.Sprintf("仅导出至本机 %q，表格 %q，从第 %d 行开始（从 0 计），共 %d 行，列 %s。请确认目录未共享。", dir, a.s("table_id"), a.i("start_row"), limit, selection)); d != nil {
		return d
	}
	if ExportDir() != dir || os.MkdirAll(dir, 0700) != nil || !LocalDirectory(dir) {
		return Failure("EXPORT_DIR", "目录不可用")
	}
	a.columnsOnly = false
	a.columns = cols
	j := &exportJob{started: time.Now(), session: c.auditSession, id: "SAP-" + rand.Text(), state: "running", args: a, total: total, limit: limit, dir: dir, screen: before, book: excelize.NewFile()}
	j.key = key
	j.hasher = sha256.New()
	j.updated = j.started
	j.guard, e = claim("export-" + j.id)
	if e != nil || j.record().save() != nil {
		j.guard.close()
		j.book.Close()
		return Failure("HISTORY_WRITE", "导出记录不可用")
	}
	c.job = j
	j.metadata = r["column_info"].([]Result)
	if !j.newSheet() {
		j.failureCode = "EXPORT_SHEET"
		j.close("failed")
		return Failure("EXPORT_FAILED", "创建失败")
	}
	return c.jobStatus(j.id, false)
}

func (j *exportJob) newSheet() bool {
	name := fmt.Sprintf("Sheet%d", j.rows/sheetRows+1)
	if j.stream != nil {
		if j.stream.Flush() != nil {
			return false
		}
		if _, err := j.book.NewSheet(name); err != nil {
			return false
		}
	}
	cols := j.args.columns
	last, err := excelize.CoordinatesToCellName(len(cols), min(sheetRows, j.limit-j.rows)+1)
	if err != nil || (j.limit > j.rows && j.book.AutoFilter(name, "A1:"+last, nil) != nil) {
		return false
	}
	j.stream, err = j.book.NewStreamWriter(name)
	if err != nil || j.stream.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}) != nil {
		return false
	}
	header := make([]any, len(cols))
	// Setting each column separately repeatedly rebuilds Excelize's column list.
	first := 1
	width := func(k string) int { return min(48, max(18, len(k)+3)) }
	for i, k := range cols {
		if exceedsCellLimit(k) {
			return false
		}
		header[i] = k
		if i+1 == len(cols) || width(k) != width(cols[i+1]) {
			if j.stream.SetColWidth(first, i+1, float64(width(k))) != nil {
				return false
			}
			first = i + 2
		}
	}
	return j.stream.SetRow("A1", header) == nil
}

// MoveFile fails atomically if the destination already exists.
func (j *exportJob) publish(temp string) bool {
	src, err := windows.UTF16PtrFromString(temp)
	if err != nil {
		return false
	}
	for n := 0; n < 1000; n++ {
		name := j.id + ".xlsx"
		if n > 0 {
			name = fmt.Sprintf("%s (%d).xlsx", j.id, n)
		}
		dst, err := windows.UTF16PtrFromString(filepath.Join(j.dir, name))
		if err != nil {
			return false
		}
		err = windows.MoveFile(src, dst)
		if err == nil {
			j.filename = name
			return true
		}
		if err != windows.ERROR_ALREADY_EXISTS && err != windows.ERROR_FILE_EXISTS {
			return false
		}
	}
	return false
}

// Each page runs on the COM apartment thread. Other calls can cancel between pages.
func (c *controller) advance() {
	j := c.job
	if j == nil || j.state != "running" {
		return
	}
	if code := c.page(j); code != "" {
		j.failureCode = code
		j.close("failed")
	}
}

// Return only fixed codes. Never forward COM messages, cell contents or paths.
func (c *controller) page(j *exportJob) string {
	fp, e := c.fingerprint()
	if e != nil || fp != j.screen {
		return "EXPORT_SCREEN"
	}
	a := j.args
	a.integers["max_rows"] = min(128, j.limit-j.rows)
	r, e := readTable(c.binding.sess, a)
	if r["restore_warning"] != nil {
		return "RESTORE_FAILED"
	}
	if e != nil {
		switch code, _ := failure(e)["code"].(string); code {
		case "SESSION_LOST", "SAP_BUSY", "TABLE_CHANGED", "SCROLL_FAILED", "PARTIAL_READ", "ROW_TOO_WIDE", "TABLE_HIDDEN":
			return code
		}
		return "EXPORT_READ"
	}
	if r["total_rows"] != j.total || !reflect.DeepEqual(r["column_info"], j.metadata) || !slices.Equal(r["columns"].([]string), a.columns) {
		return "TABLE_CHANGED"
	}
	if r["cell_error_count"] != nil && r["cell_error_count"] != 0 {
		return "PARTIAL_READ"
	}
	data := r["data"].([]Result)
	if len(data) == 0 && j.limit > 0 {
		return "EXPORT_INCOMPLETE"
	}
	for _, row := range data {
		if row["_absolute_row_index"] != a.i("start_row") {
			return "TABLE_CHANGED"
		}
		if j.hasher != nil && json.NewEncoder(j.hasher).Encode(row) != nil {
			return "EXPORT_READ"
		}
		line := make([]any, len(a.columns))
		for i, k := range a.columns {
			v := row[k]
			if v == nil {
				return "PARTIAL_READ"
			}
			s := fmt.Sprint(v)
			if exceedsCellLimit(s) {
				return "CELL_TOO_LONG"
			}
			line[i] = s
		}
		if j.rows > 0 && j.rows%sheetRows == 0 && !j.newSheet() {
			return "EXPORT_SHEET"
		}
		if j.stream.SetRow(fmt.Sprintf("A%d", j.rows%sheetRows+2), line) != nil {
			return "EXPORT_WRITE"
		}
		j.rows++
		a.integers["start_row"]++
	}
	if j.rows < j.limit {
		if j.guard != nil && time.Since(j.updated) > 3*time.Second {
			j.updated = time.Now()
			if j.record().save() != nil {
				return "HISTORY_WRITE"
			}
		}
		return ""
	}
	fp, e = c.fingerprint()
	if e != nil || fp != j.screen {
		return "EXPORT_SCREEN"
	}
	if j.rows != j.limit {
		return "EXPORT_INCOMPLETE"
	}
	if j.stream.Flush() != nil {
		return "EXPORT_WRITE"
	}
	if code := j.save(); code != "" {
		return code
	}
	if j.hasher != nil {
		j.content = fmt.Sprintf("%x", j.hasher.Sum(nil))
	}
	j.close("completed")
	if j.state != "completed" {
		return j.failureCode
	}
	if c.completed == nil {
		c.completed = map[[32]byte]*exportJob{}
	}
	for key, old := range c.completed {
		if time.Since(old.updated) > 10*time.Minute {
			delete(c.completed, key)
		}
	}
	c.completed[j.key] = j
	return ""
}

func (j *exportJob) save() string {
	if !LocalDirectory(j.dir) {
		return "EXPORT_DIR"
	}
	f, err := os.CreateTemp(j.dir, ".sap-*.partial")
	if err != nil {
		return "EXPORT_CREATE"
	}
	published := false
	defer func() {
		if !published {
			_ = os.Remove(f.Name())
		}
	}()
	if err = j.book.Write(f); err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil {
		return "EXPORT_WRITE"
	}
	if !LocalDirectory(j.dir) || !j.publish(f.Name()) {
		return "EXPORT_PUBLISH"
	}
	published = true
	return ""
}
