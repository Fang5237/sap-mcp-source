package sap

import (
	"encoding/json"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"time"
)

// Only fixed service metadata belongs here. Never serialize requests or responses.
type auditEvent struct {
	AuthorizationSource string `json:"authorization_source,omitempty"`
	Reason              string `json:"reason,omitempty"`
	Job                 string `json:"job_id,omitempty"`
	State               string `json:"state,omitempty"`
	Reused              bool   `json:"reused,omitempty"`

	Time     string `json:"time"`
	Tool     string `json:"tool"`
	OK       bool   `json:"ok"`
	Code     string `json:"code,omitempty"`
	Session  string `json:"session,omitempty"`
	Duration int64  `json:"duration_ms"`
	// Legacy local-dialog counters stay zero. The server cannot observe client approval decisions.
	Approved int `json:"approved"`
	Rejected int `json:"rejected"`
	Rows     int `json:"rows"`
}

const auditCapacity int64 = 30 << 20
const auditDate = "2006-01-02.jsonl"

func recordAudit(event auditEvent) {
	dir := filepath.Join(Home(), "audit")
	if !LocalDirectory(dir) || os.MkdirAll(dir, 0700) != nil || !LocalDirectory(dir) {
		return
	}
	appendAudit(dir, time.Now(), event, auditCapacity)
}
func appendAudit(dir string, now time.Time, event auditEvent, capacity int64) {
	// One writer per user directory, including across separate MCP processes.
	ptr, err := windows.UTF16PtrFromString(filepath.Join(dir, ".writer.lock"))
	if err != nil {
		return
	}
	var h windows.Handle
	for i := 0; i < 10; i++ {
		h, err = windows.CreateFile(ptr, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != windows.ERROR_SHARING_VIOLATION {
			break
		}
		time.Sleep(3 * time.Millisecond)
	}
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	event.Time = now.Format(time.RFC3339Nano)
	line, err := json.Marshal(event)
	if err != nil {
		return
	}
	line = append(line, 10)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	today := now.Format(auditDate)
	cutoff := now.AddDate(0, 0, -29).Format(auditDate)
	remaining := capacity - int64(len(line))
	if remaining < 0 {
		return
	}
	// ReadDir sorts by filename. Keep newest complete days first.
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		name := entry.Name()
		if _, err := time.Parse(auditDate, name); err != nil || entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			if name == today {
				return
			}
			continue
		}
		if name < cutoff || info.Size() > remaining {
			if name == today {
				return
			}
			if os.Remove(filepath.Join(dir, name)) != nil {
				return
			}
			continue
		}
		remaining -= info.Size()
	}
	f, err := os.OpenFile(filepath.Join(dir, today), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(line)
}

func operationReason(name string) string {
	switch name {
	case "sap_read_field", "sap_read_fields":
		return "field_values"
	case "sap_read_table":
		return "table_values"
	case "sap_send_key":
		return "key_operation"
	case "sap_execute_transaction", "sap_set_field", "sap_set_batch_fields", "sap_select_checkbox":
		return "field_operation"
	case "sap_export_excel":
		return "local_export"
	}
	return "action"
}
