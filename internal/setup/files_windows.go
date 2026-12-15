package setup

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

func read(path string) ([]byte, error) {
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return nil, nil
	}
	return b, e
}
func write(path string, b []byte) error {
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
	src, e := windows.UTF16PtrFromString(f.Name())
	if e != nil {
		return e
	}
	dest, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	if exists(path) {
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
	if !bytes.Equal(now, ch.before) {
		return errors.New("检测到其他程序在修改配置，请稍后重试")
	}
	if ch.after == nil {
		if now == nil {
			return nil
		}
		return os.Remove(ch.path)
	}
	return write(ch.path, ch.after)
}
func transact(root string, changes []change) error {
	dir := filepath.Join(root, "backups", time.Now().Format("20060102-150405.000000000"))
	for _, ch := range changes {
		if len(ch.before) == 0 {
			continue
		}
		sealed, e := encrypted(ch.before)
		if e != nil {
			return e
		}
		if e = write(filepath.Join(dir, ch.client+".dpapi"), sealed); e != nil {
			return e
		}
	}
	for i, ch := range changes {
		if e := ch.commit(); e != nil {
			rollback := []error{fmt.Errorf("%s: %w", ch.client, e)}
			for j := i - 1; j >= 0; j-- {
				prior := changes[j]
				prior.before, prior.after = prior.after, prior.before
				rollback = append(rollback, prior.commit())
			}
			return errors.Join(rollback...)
		}
	}
	return nil
}
