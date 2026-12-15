package setup

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

var restoreFailed = errors.New("未能恢复全部原配置，请停止操作并联系 IT 核对本地备份")

// MaintenanceMessage keeps recovery errors visible even when the original
// failure was a common Windows I/O error.
func MaintenanceMessage(err error) string {
	switch {
	case errors.Is(err, restoreFailed):
		return restoreFailed.Error()
	case errors.Is(err, windows.ERROR_DISK_FULL), errors.Is(err, windows.ERROR_HANDLE_DISK_FULL):
		return "磁盘空间不足。请释放本地磁盘空间后重试。"
	case errors.Is(err, windows.ERROR_SHARING_VIOLATION), errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return "文件正在使用。请完全退出相关客户端和配置编辑器后重试。"
	case errors.Is(err, os.ErrPermission), errors.Is(err, windows.ERROR_WRITE_PROTECT):
		return "文件或目录不可读写。请退出相关客户端，检查当前用户的目录权限，仍无法操作时联系 IT。"
	default:
		return err.Error()
	}
}

func read(path string) ([]byte, error) {
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return nil, nil
	}
	return b, e
}
func write(path string, b []byte) error {
	return publish(path, b, exists(path))
}

// Use extended paths for the native file APIs even on systems without
// long-path opt-in. Keep ordinary paths in client configuration and history.
func nativePath(path string) (*uint16, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	switch {
	case strings.HasPrefix(p, "\\\\?\\"), strings.HasPrefix(p, "\\\\.\\"):
	case strings.HasPrefix(p, "\\\\"):
		p = "\\\\?\\UNC\\" + p[2:]
	default:
		p = "\\\\?\\" + p
	}
	return windows.UTF16PtrFromString(p)
}
func publish(path string, b []byte, replace bool) error {
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".sap-new-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	err := f.Close()
	if e != nil {
		return e
	}
	if err != nil {
		return err
	}
	src, e := nativePath(f.Name())
	if e != nil {
		return e
	}
	dest, e := nativePath(path)
	if e != nil {
		return e
	}
	if replace {
		// Preserve the original DACL when replacing an existing user config.
		ok, _, err := replaceFile.Call(uintptr(unsafe.Pointer(dest)), uintptr(unsafe.Pointer(src)), 0, 0, 0, 0)
		if ok == 0 {
			return err
		}
		return nil
	}
	return windows.MoveFileEx(src, dest, windows.MOVEFILE_WRITE_THROUGH)
}
func encrypted(b []byte) ([]byte, error) {
	if len(b) == 0 {
		return []byte{}, nil
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	if e := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); e != nil {
		return nil, e
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return bytes.Clone(unsafe.Slice(out.Data, int(out.Size))), nil
}

type change struct {
	client, path  string
	before, after []byte
}

func (ch change) commit() error {
	now, e := read(ch.path)
	if e != nil {
		return e
	}
	if (now == nil) != (ch.before == nil) || !bytes.Equal(now, ch.before) {
		return errors.New("检测到其他程序在修改配置，请稍后重试")
	}
	if ch.after == nil {
		if now == nil {
			return nil
		}
		return os.Remove(ch.path)
	}
	return publish(ch.path, ch.after, ch.before != nil)
}
func transact(root string, changes []change) error {
	return transactWith(root, changes, change.commit)
}
func transactWith(root string, changes []change, commit func(change) error) error {
	dir := filepath.Join(root, "backups", time.Now().Format("20060102-150405.000000000"))
	for _, ch := range changes {
		if len(ch.before) == 0 {
			continue
		}
		sealed, e := encrypted(ch.before)
		if e != nil {
			return e
		}
		if e = publish(filepath.Join(dir, ch.client+".dpapi"), sealed, false); e != nil {
			return e
		}
	}
	for i, ch := range changes {
		if e := commit(ch); e != nil {
			rollback := []error{fmt.Errorf("%s: %w", ch.client, e)}
			for j := i - 1; j >= 0; j-- {
				prior := changes[j]
				// A config that could not be restored may still reference this binary.
				if prior.client == "program" && len(rollback) > 1 {
					break
				}
				prior.before, prior.after = prior.after, prior.before
				if err := commit(prior); err != nil {
					rollback = append(rollback, fmt.Errorf("%s 恢复失败: %w", prior.client, err))
				}
			}
			if len(rollback) > 1 {
				rollback = append(rollback, restoreFailed)
			}
			return errors.Join(rollback...)
		}
	}
	return nil
}
