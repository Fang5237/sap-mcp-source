package sap

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

// Run with the actual 2.1.0 center and a private test build, never a live profile.
func TestUpgradeDuringExport(t *testing.T) {
	prior, next := os.Getenv("SAP_TEST_EXPORT_V210"), os.Getenv("SAP_TEST_EXPORT_NEXT")
	if prior == "" && next == "" {
		t.Skip("requires two packaged centers")
	}
	if !filepath.IsAbs(prior) || !filepath.IsAbs(next) {
		t.Fatal("expected absolute center paths")
	}
	home := t.TempDir()
	for _, key := range []string{"USERPROFILE", "LOCALAPPDATA", "APPDATA", "HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "TEMP", "TMP"} {
		t.Setenv(key, home)
	}
	center := func(exe, action, version string) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		args := []string{action, "--client", "workbuddy", "--arch", runtime.GOARCH, "--json"}
		if action == "apply-update" {
			args = append(args, "--confirm", version)
		}
		raw, err := exec.CommandContext(ctx, exe, args...).Output()
		var result Result
		if err != nil || json.Unmarshal(raw, &result) != nil || result["ok"] != true || result["installed_version"] != version || result["arch"] != runtime.GOARCH {
			t.Fatalf("%s: %v %s", action, err, raw)
		}
	}
	center(prior, "install-new", "2.1.0")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(Home(), "export-dir"), []byte(dir), 0600); err != nil {
		t.Fatal(err)
	}
	c, g := tableController(t)
	g.rows = 1662
	run := func(name string, params Result) Result {
		raw, _ := json.Marshal(params)
		return c.secure(Request{"sap_" + name, raw})
	}
	start := run("export_excel", Result{"table_id": "grid", "columns": []string{"MATNR"}})
	id := start["job_id"]
	if id == nil {
		t.Fatal(start)
	}
	for c.job.rows < 384 && c.job.state == "running" {
		c.advance()
	}
	if c.job.rows != 384 || c.job.state != "running" {
		t.Fatal(c.job.state, c.job.rows)
	}
	center(next, "apply-update", Version)
	status := run("get_export_status", Result{"job_id": id})
	if status["rows"] != 1662 || status["state"] != "completed" || status["job_id"] != id {
		t.Fatal(status)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	book, err := excelize.OpenFile(filepath.Join(dir, c.job.filename))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	rows, err := book.GetRows("Sheet1")
	if err != nil || len(rows) != 1663 {
		t.Fatal(len(rows), err)
	}
	t.Logf("2.1.0 -> %s at row 384, same job completed, one workbook, 1662 data rows", Version)
}
