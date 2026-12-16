package permissions

import (
	"bytes"
	"context"
	"errors"
	"sap-gui-stable/internal/setup"
)

type Snapshot struct {
	Client, Path, Status string
	Modes                map[string]Mode
	Warnings             map[string]string
	Installed            bool
	file                 setup.PermissionFile
}

func Load(client string) (*Snapshot, error) {
	env, e := setup.User()
	if e != nil {
		return nil, e
	}
	return load(env, client)
}
func load(env setup.Environment, client string) (*Snapshot, error) {
	return parseFile(client, env.PermissionFile)
}
func Reader(ctx context.Context) func(string) (*Snapshot, error) {
	env, e := setup.User()
	if e != nil {
		return func(string) (*Snapshot, error) { return nil, e }
	}
	read := env.PermissionReader(ctx)
	return func(client string) (*Snapshot, error) { return parseFile(client, read) }
}
func parseFile(client string, read func(string) (setup.PermissionFile, error)) (*Snapshot, error) {
	f, e := read(client)
	if e != nil {
		return nil, e
	}
	s := &Snapshot{Client: client, Path: f.Path, Installed: f.Installed, file: f, Status: "未安装，请先在管理中心安装或修复"}
	if !f.Installed {
		return s, nil
	}
	var names []string
	for _, t := range Catalog() {
		names = append(names, t.Name)
	}
	s.Modes, s.Warnings, e = Parse(client, f.Data, names)
	if e != nil {
		return nil, e
	}
	s.Status = "已安装 · 显示用户配置"
	return s, nil
}
func Apply(targets []*Snapshot, changes map[string]Mode) error {
	env, e := setup.User()
	if e != nil {
		return e
	}
	return apply(env, targets, changes)
}
func apply(env setup.Environment, targets []*Snapshot, changes map[string]Mode) error {
	if len(targets) == 0 {
		return errors.New("请选择客户端")
	}
	known := map[string]bool{}
	for _, t := range Catalog() {
		known[t.Name] = true
	}
	for name, m := range changes {
		if !known[name] || (m != Allow && m != Default && m != Ask && m != Deny) {
			return errors.New("工具或权限无效")
		}
	}
	var files []setup.PermissionFile
	for _, s := range targets {
		if s == nil || !s.Installed || s.Client != s.file.Client {
			return errors.New("请先安装并核对客户端")
		}
		files = append(files, s.file)
	}
	expected := make(map[string][]byte, len(files))
	err := env.SavePermissions(files, func(f setup.PermissionFile) ([]byte, error) {
		next, err := Edit(f.Client, f.Data, changes)
		if err != nil {
			return nil, err
		}
		modes, _, err := Parse(f.Client, next, sortedPermissionChanges(changes))
		if err != nil {
			return nil, err
		}
		for name, mode := range changes {
			// Default may still inherit restrictions such as a native whitelist.
			if mode != Default && modes[name] != mode {
				return nil, errors.New("无法核对目标权限，请检查客户端配置")
			}
		}
		expected[f.Client] = next
		return next, nil
	})
	if err != nil {
		return err
	}
	readBack := env.PermissionReader(context.Background())
	for _, f := range files {
		actual, err := readBack(f.Client)
		if err != nil || !actual.Installed || actual.Path != f.Path || !bytes.Equal(actual.Data, expected[f.Client]) {
			return errors.New("配置已写入，回读时无法核对，请重新读取各客户端配置后再操作")
		}
	}
	return nil
}
func Restore(client string) error {
	env, e := setup.User()
	if e != nil {
		return e
	}
	f, e := env.PermissionFile(client)
	if e != nil {
		return e
	}
	return env.SavePermissions([]setup.PermissionFile{f}, nil)
}
func Guidance(client string) string {
	if client == "codex" {
		return "请新建对话或在 Codex 中重载 MCP。旧对话可能仍按原权限执行，请暂停使用。"
	}
	return "请等待几秒并核对权限。若仍未生效，请新建对话或完全退出客户端后重开（含托盘）。"
}
