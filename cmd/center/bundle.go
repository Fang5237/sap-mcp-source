package main

import (
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"strings"
)

//go:embed payload
var payload embed.FS
var damaged = errors.New("内置资源缺失或校验失败，请重新获取管理中心。")

type manifest struct {
	Version string
	Files   map[string]string
}

func resources() (manifest, error) {
	var m manifest
	b, e := payload.ReadFile("payload/index.json")
	if e != nil || json.Unmarshal(b, &m) != nil || m.Version != sap.Version || m.Files["使用手册.html"] == "" || m.Files["THIRD-PARTY.txt"] == "" {
		return m, damaged
	}
	return m, nil
}
func (m manifest) get(name string) ([]byte, error) {
	b, e := payload.ReadFile("payload/" + name)
	if e != nil || len(b) == 0 || fmt.Sprintf("%x", sha256.Sum256(b)) != m.Files[name] {
		return nil, damaged
	}
	return b, nil
}
func serviceBytes(arch string) ([]byte, error) {
	m, e := resources()
	if e != nil {
		return nil, e
	}
	b, e := m.get("windows-" + arch + ".exe")
	if e != nil {
		return nil, e
	}
	f, e := pe.NewFile(bytes.NewReader(b))
	if e != nil {
		return nil, damaged
	}
	defer f.Close()
	if f.Machine != map[string]uint16{"386": pe.IMAGE_FILE_MACHINE_I386, "amd64": pe.IMAGE_FILE_MACHINE_AMD64}[arch] {
		return nil, damaged
	}
	return b, nil
}
func manual(root string) (string, error) {
	m, e := resources()
	if e != nil {
		return "", e
	}
	dir := filepath.Join(root, "manual", sap.Version)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return "", e
	}
	for name := range m.Files {
		if name == "windows-386.exe" || name == "windows-amd64.exe" {
			continue
		}
		if filepath.Base(name) != name || !strings.Contains("|.html|.png|.txt|", "|"+filepath.Ext(name)+"|") {
			return "", damaged
		}
		b, e := m.get(name)
		if e != nil {
			return "", e
		}
		p := filepath.Join(dir, name)
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, b) {
			continue
		}
		f, err := os.CreateTemp(dir, "manual-*")
		if err != nil {
			return "", err
		}
		_, err = f.Write(b)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(f.Name(), p)
		}
		if err != nil {
			os.Remove(f.Name())
			return "", err
		}
	}
	return filepath.Join(dir, "使用手册.html"), nil
}
