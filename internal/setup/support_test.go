package setup

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"strings"
	"testing"
)

func TestPreviewDoesNotCreateDirectories(t *testing.T) {
	env := sandbox(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dest := filepath.Join(t.TempDir(), "missing-private-export")
	if err := write(filepath.Join(sap.Home(), "export-dir"), []byte(dest)); err != nil {
		t.Fatal(err)
	}
	preview := env.SupportPreview().Text()
	for _, dir := range []string{dest, filepath.Join(env.Root, "diagnostics")} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("preview created directory", dir, err)
		}
	}
	if !strings.Contains(preview, "尚未创建") || strings.Contains(preview, dest) {
		t.Fatal(preview)
	}
}

func TestSupportPreview(t *testing.T) {
	env := sandbox(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := SetExportDir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	preview := env.SupportPreview()
	if strings.Contains(preview.Text(), env.Root) || strings.Contains(preview.Text(), "private") || strings.Contains(preview.Text(), "123456") || !strings.Contains(preview.Text(), "45") {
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

func TestSupportInstalledAndDamagedProfiles(t *testing.T) {
	env := sandbox(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	if err := SetExportDir(dir); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "private-source")
	if err := os.WriteFile(source, []byte("private-program"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Apply("install", Clients, source); err != nil {
		t.Fatal(err)
	}
	if err := write(filepath.Join(env.Root, "logs", "raw.txt"), []byte("private-log")); err != nil {
		t.Fatal(err)
	}
	check := func(expected string) {
		t.Helper()
		preview := env.SupportPreview().Text()
		for _, marker := range []string{env.Root, dir, "private", "123456", ".exe", ".json", ".toml", "\\"} {
			if strings.Contains(preview, marker) {
				t.Fatal("unexpected source data in preview")
			}
		}
		if !strings.Contains(preview, expected) {
			t.Fatal("missing status", expected)
		}
	}
	check("配置正常")
	if err := write(env.Files["claude"], []byte("private-config")); err != nil {
		t.Fatal(err)
	}
	check("配置或程序异常")
	if err := write(filepath.Join(env.Root, "state.json"), []byte("private-state")); err != nil {
		t.Fatal(err)
	}
	check("安装记录异常")
}

func TestSupportNoOverwriteOrPartialFiles(t *testing.T) {
	root := t.TempDir()
	preview := SupportPreview{body: "测试摘要\r\n第二行"}
	first, err := preview.Save(root)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if name, err := (SupportPreview{body: "different"}).saveTo(first); err == nil || name != "" {
		t.Fatal("overwrote previous report")
	}
	second, err := preview.Save(root)
	if err != nil || second == first {
		t.Fatal(second, err)
	}
	for _, p := range []string{first, second} {
		if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, original) {
			t.Fatal("report changed", err)
		}
	}
	files, err := os.ReadDir(filepath.Dir(first))
	if err != nil || len(files) != 2 {
		t.Fatal("temporary files left", files, err)
	}
	if name, err := (SupportPreview{}).Save(root); err == nil || name != "" {
		t.Fatal("empty report")
	}
}
