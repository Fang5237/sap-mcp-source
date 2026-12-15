package sap

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
)

func ExportDir() string {
	b, e := os.ReadFile(filepath.Join(Home(), "export-dir"))
	if e == nil {
		p := strings.TrimSpace(string(b))
		if filepath.IsAbs(p) && !strings.HasPrefix(p, "\\") {
			return p
		}
		return ""
	}
	if !os.IsNotExist(e) {
		return ""
	}
	base, e := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if e != nil {
		return ""
	}
	return filepath.Join(base, "SAP智能助手", "导出报表")
}
