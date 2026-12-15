package setup

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"strings"
)

// SupportPreview is a snapshot of fixed-format status lines only. Do not
// include the UI text, file paths, raw errors, live session data or logs.
type SupportPreview struct{ body string }

func (env Environment) SupportPreview() SupportPreview {
	mode := "辅助查询"
	ro := sap.ReadOnly()
	if ro {
		mode = "只读"
	}
	arch := DetectArch()
	if arch == "" {
		arch = "未识别，请核对 SAP GUI 位数"
	}
	return SupportPreview{strings.Join([]string{"SAP 智能助手 " + sap.Version, systemSummary(false), "SAP GUI 位数    " + arch, fmt.Sprintf("%s模式    预期 %d 项工具", mode, len(sap.ToolsForMode(ro))), env.Summary()}, "\r\n")}
}
func (s SupportPreview) Text() string { return s.body }
func (s SupportPreview) Save(root string) (string, error) {
	dir := filepath.Join(root, "diagnostics")
	if s.body == "" || !sap.LocalDirectory(dir) {
		return "", os.ErrInvalid
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if !sap.LocalDirectory(dir) {
		return "", os.ErrInvalid
	}
	return s.saveTo(filepath.Join(dir, "SAP-diagnostics-"+rand.Text()+".zip"))
}

func (s SupportPreview) saveTo(path string) (string, error) {
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	w, err := z.Create("summary.txt")
	if err == nil {
		_, err = w.Write([]byte(s.body))
	}
	if e := z.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	if err := publish(path, data.Bytes(), false); err != nil {
		return "", err
	}
	return path, nil
}
