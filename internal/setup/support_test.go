package setup

import (
	"archive/zip"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestSupportPreview(t *testing.T) {
	env := sandbox(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := SetExportDir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	preview := env.SupportPreview()
	if strings.Contains(preview.Text(), env.Root) || strings.Contains(preview.Text(), "private") || strings.Contains(preview.Text(), "123456") || !strings.Contains(preview.Text(), "29") {
		t.Fatal(preview.Text())
	}
	if err := SetReadOnly(true); err != nil {
		t.Fatal(err)
	}
	path, err := preview.Save(env.Root)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != filepath.Join(env.Root, "diagnostics") {
		t.Fatal(path)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 1 || z.File[0].Name != "summary.txt" {
		t.Fatal("unexpected file")
	}
	f, err := z.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil || string(b) != preview.Text() {
		t.Fatal("preview changed", err)
	}
	if _, err = preview.Save("relative"); err == nil {
		t.Fatal("relative path")
	}
}
