package sap

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
)

func LocalDirectory(path string) bool {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 {
		return false
	}
	root, e := windows.UTF16PtrFromString(filepath.VolumeName(path) + string(filepath.Separator))
	if e != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return false
	}
	for dir := filepath.Clean(path); ; dir = filepath.Dir(dir) {
		p, e := windows.UTF16PtrFromString(dir)
		if e != nil {
			return false
		}
		attrs, e := windows.GetFileAttributes(p)
		if e == nil {
			return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 && attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0 && localResolved(dir)
		}
		if !os.IsNotExist(e) || filepath.Dir(dir) == dir {
			return false
		}
	}
}
func localResolved(dir string) bool {
	p, e := filepath.EvalSymlinks(dir)
	return e == nil && strings.EqualFold(filepath.Clean(dir), p)
}
func ExportDir() string {
	p := configuredDir()
	if !LocalDirectory(p) {
		return ""
	}
	return p
}
func configuredDir() string {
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
