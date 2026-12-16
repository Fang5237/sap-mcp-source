package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"slices"
	"unsafe"
)

type PermissionFile struct {
	Client, Path string
	Installed    bool
	Data         []byte
	registration []byte
}

var stalePermission = errors.New("配置已变化，请重新打开权限设置核对后再保存")

// PermissionReader holds one inspection for a single UI load or write phase.
func (env Environment) PermissionReader(ctx context.Context) func(string) (PermissionFile, error) {
	s, inspectErr := env.inspectContext(ctx)
	return func(client string) (PermissionFile, error) {
		var f PermissionFile
		if !slices.Contains(Clients, client) {
			return f, errors.New("未知客户端")
		}
		if inspectErr != nil {
			return f, inspectErr
		}
		if err := ctx.Err(); err != nil {
			return f, err
		}
		var err error
		if err = s.issues[client]; err != nil {
			return f, err
		}
		p := env.Files[client]
		switch client {
		case "workbuddy":
			p = filepath.Join(filepath.Dir(p), "settings.json")
		case "claude":
			dir := filepath.Dir(p)
			if local("CLAUDE_CONFIG_DIR", "") == "" {
				dir = filepath.Join(dir, ".claude")
			}
			p = filepath.Join(dir, "settings.json")
		}
		f = PermissionFile{client, p, current(s.states[client]) != "", nil, s.files[client]}
		if client == "codex" {
			f.Data = bytes.Clone(f.registration)
		} else {
			f.Data, err = read(p)
		}
		return f, err
	}
}
func (env Environment) PermissionFile(client string) (PermissionFile, error) {
	return env.PermissionReader(context.Background())(client)
}

type permissionBackup struct {
	Path   string
	Before []byte
	After  [32]byte
}

func unsealPermission(data []byte) (permissionBackup, error) {
	var b permissionBackup
	bad := errors.New("权限备份不存在或无法验证")
	if len(data) == 0 {
		return b, bad
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out) != nil {
		return b, bad
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	if json.Unmarshal(unsafe.Slice(out.Data, int(out.Size)), &b) != nil {
		return b, bad
	}
	return b, nil
}
func (env Environment) SavePermissions(files []PermissionFile, transform func(PermissionFile) ([]byte, error)) error {
	name, _ := windows.UTF16PtrFromString("Local" + string(os.PathSeparator) + "SAPGUIStable.Setup")
	h, err := windows.CreateMutex(nil, false, name)
	if h != 0 {
		defer windows.CloseHandle(h)
	}
	if err != nil {
		return errors.New("安装或权限设置正在运行，请稍后重试")
	}
	seen := map[string]bool{}
	var changes []change
	readCurrent := env.PermissionReader(context.Background())
	for _, old := range files {
		f, e := readCurrent(old.Client)
		if e != nil {
			return e
		}
		if !f.Installed || seen[f.Path] || old.Path != f.Path || !bytes.Equal(old.registration, f.registration) || !slices.Equal(old.Data, f.Data) || (old.Data == nil) != (f.Data == nil) {
			return stalePermission
		}
		seen[f.Path] = true
		path := filepath.Join(env.Root, "permissions", f.Client+".dpapi")
		saved, e := read(path)
		if e != nil {
			return e
		}
		var next, backup []byte
		if transform == nil {
			b, e := unsealPermission(saved)
			if e != nil {
				return e
			}
			if b.Path != f.Path || f.Data == nil || b.After != sha256.Sum256(f.Data) {
				return stalePermission
			}
			next = b.Before
		} else {
			next, e = transform(f)
			if e != nil {
				return e
			}
			if bytes.Equal(f.Data, next) {
				continue
			}
			if len(next) == 0 {
				return errors.New("权限配置为空")
			}
			raw, e := json.Marshal(permissionBackup{f.Path, f.Data, sha256.Sum256(next)})
			if e != nil {
				return e
			}
			backup, e = encrypted(raw)
			if e != nil {
				return e
			}
		}
		if f.Client == "codex" {
			target := currentPathForPermission(env, f.Client)
			if target == "" {
				return stalePermission
			}
			check, e := edit("codex", next, target, target)
			if e != nil || !bytes.Equal(check, next) {
				return stalePermission
			}
		}
		changes = append(changes, change{f.Client + "-restore", path, saved, backup}, change{f.Client, f.Path, f.Data, next})
	}
	return transact(env.Root, changes)
}
func currentPathForPermission(env Environment, client string) string {
	h, _, e := env.load()
	if e != nil {
		return ""
	}
	return current(h[client])
}
