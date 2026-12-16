package sap

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// Records are local, one atomic file per job. No SAP arguments or cell data.
type ExportRecord struct {
	ID, State, File, Directory, Failure, Checksum string
	Rows, Total                                   int
	Updated                                       time.Time
}

var validJob = regexp.MustCompile("^SAP-[A-Z2-7]{26}$")

func historyRoot() string { return filepath.Join(Home(), "exports") }
func (j *exportJob) record() ExportRecord {
	return ExportRecord{ID: j.id, State: j.state, Rows: j.rows, Total: j.limit, Directory: j.dir, File: j.filename, Failure: j.failureCode, Updated: j.updated, Checksum: j.checksum}
}
func (r ExportRecord) save() error {
	root := historyRoot()
	if !validJob.MatchString(r.ID) || !LocalDirectory(root) {
		return os.ErrInvalid
	}
	if e := os.MkdirAll(root, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(root, ".job-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(r)
	closed := f.Close()
	if e != nil {
		return e
	}
	if closed != nil {
		return closed
	}
	return os.Rename(f.Name(), filepath.Join(root, r.ID+".json"))
}
func loadRecord(id string) (ExportRecord, bool) {
	var r ExportRecord
	if !validJob.MatchString(id) || !LocalDirectory(historyRoot()) {
		return r, false
	}
	path := filepath.Join(historyRoot(), id+".json")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
		return r, false
	}
	b, e := os.ReadFile(path)
	if e != nil || json.Unmarshal(b, &r) != nil || r.ID != id || r.Rows < 0 || r.Total < r.Rows || r.Updated.IsZero() {
		return r, false
	}
	switch r.State {
	case "running":
		if !taken("export-" + id) {
			r.State = "interrupted"
			r.Failure = "WORKER_EXIT"
		}
	case "completed":
		if r.Rows != r.Total || !regexp.MustCompile("^"+id+"( [(][0-9]+[)])?[.]xlsx$").MatchString(r.File) {
			return r, false
		}
	case "failed", "interrupted":
		switch r.Failure {
		case "EXPORT_SCREEN", "RESTORE_FAILED", "EXPORT_READ", "TABLE_CHANGED", "PARTIAL_READ", "EXPORT_INCOMPLETE", "CELL_TOO_LONG", "EXPORT_SHEET", "EXPORT_WRITE", "HISTORY_WRITE", "EXPORT_DIR", "EXPORT_CREATE", "EXPORT_PUBLISH", "WORKER_EXIT":
		default:
			r.Failure = "UNKNOWN_FAILURE"
		}
	case "cancelled":
	default:
		return r, false
	}
	return r, true
}
func RecentExports() []ExportRecord {
	var out []ExportRecord
	if !LocalDirectory(historyRoot()) {
		return out
	}
	entries, _ := os.ReadDir(historyRoot())
	for _, entry := range entries {
		n := entry.Name()
		if filepath.Ext(n) != ".json" {
			continue
		}
		if r, ok := loadRecord(n[:len(n)-5]); ok {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}
func (r ExportRecord) digest() string {
	if !LocalDirectory(r.Directory) || r.File == "" || filepath.Base(r.File) != r.File {
		return ""
	}
	p := filepath.Join(r.Directory, r.File)
	s, e := os.Lstat(p)
	if e != nil || !s.Mode().IsRegular() {
		return ""
	}
	f, e := os.Open(p)
	if e != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return ""
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
func (r ExportRecord) intact() bool { return r.Checksum != "" && r.Checksum == r.digest() }
func (r ExportRecord) status() Result {
	v := Result{"job_id": r.ID, "state": r.State, "rows": r.Rows, "total_rows": r.Total, "terminal": r.State != "running", "next_action": "stop"}
	switch r.State {
	case "completed":
		if !r.intact() {
			v["state"] = "unavailable"
			v["failure_code"] = "FILE_MISSING_OR_CHANGED"
		} else {
			v["file_name"] = r.File
			v["next_action"] = "report_to_user_and_stop"
		}
	case "running":
		v["next_action"] = "wait_for_same_job"
	case "failed", "interrupted":
		v["failure_code"] = r.Failure
	}
	return Success(v)
}
