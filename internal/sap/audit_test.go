package sap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuditRotation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 13, 45, 0, 0, time.Local)
	path := func(days int) string { return filepath.Join(dir, now.AddDate(0, 0, -days).Format(auditDate)) }
	other := filepath.Join(dir, "notes.jsonl")
	for _, p := range []string{path(29), path(30), other} {
		if err := os.WriteFile(p, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	event := auditEvent{Tool: "sap_read_table", Rows: 42, Approved: 1, Duration: 123, Session: "random"}
	appendAudit(dir, now, event, auditCapacity)
	if _, err := os.Stat(path(30)); !os.IsNotExist(err) {
		t.Fatal("expired")
	}
	if _, err := os.Stat(path(29)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path(0))
	if err != nil {
		t.Fatal(err)
	}
	var got auditEvent
	if json.Unmarshal(data, &got) != nil || got.Rows != 42 || got.Duration != 123 || got.Approved != 1 {
		t.Fatal(string(data))
	}
	appendAudit(dir, now, event, int64(2*len(data)))
	appendAudit(dir, now, event, int64(2*len(data)))
	data, err = os.ReadFile(path(0))
	if err != nil || strings.Count(string(data), "sap_read_table") != 2 {
		t.Fatal(err, string(data))
	}
	if _, err := os.Stat(path(29)); !os.IsNotExist(err) {
		t.Fatal("capacity")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
}
