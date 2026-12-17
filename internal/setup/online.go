package setup

import (
	"bytes"
	"errors"
	"path/filepath"
	"sap-gui-stable/internal/update"
	"strings"
)

func ForClient(name string) (Environment, error) {
	if !update.ValidClient(name) {
		return Environment{}, invalid
	}
	if name == DesktopClient {
		return Desktop()
	}
	return User()
}
func versionOf(p string) string {
	dir := filepath.Base(filepath.Dir(p))
	i := strings.LastIndexByte(dir, '-')
	if i <= 0 {
		return ""
	}
	return dir[:i]
}
func (env Environment) Installed(name string) (version, arch string, err error) {
	h, _, e := env.load()
	if e != nil {
		return "", "", e
	}
	p := current(h[name])
	if p == "" {
		return "", "", nil
	}
	if !intact(p) {
		return "", "", errors.New("已安装程序损坏，请使用管理中心修复")
	}
	data, e := read(env.Files[name])
	if e != nil {
		return "", "", e
	}
	after, e := edit(name, data, p, p)
	if e != nil || !bytes.Equal(data, after) {
		return "", "", conflict
	}
	return versionOf(p), archOf(p), nil
}
func (env Environment) Online(name, arch string, binary []byte, initial bool) error {
	job := &upgrade{binary: binary, probe: verifyService, online: !initial, initial: initial, arch: arch}
	_, e := env.run("install", []string{name}, "", nil, job)
	return e
}

func (env Environment) RollbackOnline(name string) error {
	return update.Rollback(name, func() (string, error) {
		if _, err := env.Apply("rollback", []string{name}, ""); err != nil {
			return "", err
		}
		v, _, err := env.Installed(name)
		return v, err
	})
}
