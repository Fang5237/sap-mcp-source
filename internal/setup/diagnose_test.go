package setup

import (
	"os"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"slices"
	"strings"
	"testing"
)

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	if sap.ReadOnly() || len(sap.VisibleTools()) != 29 {
		t.Fatal("default mode")
	}
	if e := SetReadOnly(true); e != nil || !sap.ReadOnly() {
		t.Fatal(e)
	}
	blocked := strings.Fields("sap_connect sap_execute_transaction sap_send_key sap_set_field sap_set_batch_fields sap_press_button sap_select_checkbox sap_run_query_template")
	for _, v := range sap.VisibleTools() {
		if slices.Contains(blocked, v.Name) {
			t.Fatal(v.Name)
		}
	}
	if len(sap.VisibleTools()) != len(sap.Tools())-len(blocked) {
		t.Fatal(len(sap.VisibleTools()))
	}
	if e := SetReadOnly(false); e != nil || sap.ReadOnly() {
		t.Fatal(e)
	}
	if sap.LocalDirectory("//server/share") || sap.LocalDirectory("relative") || !sap.LocalDirectory(filepath.Join(dir, "new", "nested")) {
		t.Fatal("local directory policy")
	}
	if SetExportDir("relative") == nil || SetExportDir(dir) != nil || sap.ExportDir() != dir {
		t.Fatal("directory")
	}
	if !strings.Contains(SystemSummary(), "GB") {
		t.Fatal("disk")
	}
	if e := os.Mkdir(filepath.Join(sap.Home(), "readonly"), 0700); e != nil || !sap.ReadOnly() {
		t.Fatal("invalid mode marker")
	}
}
