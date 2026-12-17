package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"unsafe"
)

// No executable payload in the journal. Restore only files still matching our write.
type undo struct {
	Client, Path string
	Before       []byte
	After        [32]byte
	Removed      bool
}

func (env Environment) journal() string { return filepath.Join(env.Root, "pending.dpapi") }
func (env Environment) beginUpgrade(changes []change) error {
	var items []undo
	for _, ch := range changes {
		items = append(items, undo{ch.client, ch.path, ch.before, sha256.Sum256(ch.after), ch.after == nil})
	}
	raw, e := json.Marshal(items)
	if e != nil {
		return e
	}
	sealed, e := encrypted(raw)
	if e != nil {
		return e
	}
	return publish(env.journal(), sealed, false)
}
func (env Environment) Recover() error {
	release, e := lockSetup()
	if e != nil {
		return e
	}
	defer release()
	return env.resume()
}
func (env Environment) resume() error {
	b, e := read(env.journal())
	if e != nil || b == nil {
		return e
	}
	if len(b) == 0 {
		return restoreFailed
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	if windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out) != nil {
		return restoreFailed
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	var items []undo
	if json.Unmarshal(unsafe.Slice(out.Data, int(out.Size)), &items) != nil || len(items) == 0 {
		return restoreFailed
	}
	for i := len(items) - 1; i >= 0; i-- {
		v := items[i]
		switch v.Client {
		case "program":
			if !env.pathValid(v.Path) || v.Before != nil {
				return restoreFailed
			}
		case "state":
			if v.Path != filepath.Join(env.Root, "state.json") {
				return restoreFailed
			}
		default:
			if env.Files[v.Client] != v.Path || v.Path == "" {
				return restoreFailed
			}
		}
		now, err := read(v.Path)
		if err != nil {
			return restoreFailed
		}
		if (now == nil) == (v.Before == nil) && bytes.Equal(now, v.Before) {
			continue
		}
		if (now == nil) != v.Removed || sha256.Sum256(now) != v.After {
			return restoreFailed
		}
		if (change{v.Client, v.Path, now, v.Before}).commit("") != nil {
			return restoreFailed
		}
		if v.Client == "program" {
			_ = os.Remove(filepath.Dir(v.Path))
		}
	}
	return os.Remove(env.journal())
}
func (env Environment) commitUpgrade(changes []change, target string, names []string, u *upgrade) error {
	if len(changes) == 0 {
		return env.validate(names, target, u)
	}
	if e := env.beginUpgrade(changes); e != nil {
		return e
	}
	e := transact(env.Root, changes)
	if e == nil {
		e = env.validate(names, target, u)
	}
	if e == nil {
		e = os.Remove(env.journal())
	}
	if e != nil {
		return errors.Join(e, env.resume())
	}
	return nil
}
