package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"time"
)

func updateDir() (string, error) {
	d := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(d) {
		return "", errors.New("缺少 LOCALAPPDATA")
	}
	return filepath.Join(d, "SAPGUIStable", "updates"), nil
}
func root() (string, error) {
	d, err := updateDir()
	if err != nil {
		return "", err
	}
	return d, os.MkdirAll(d, 0700)
}

var ErrBusy = errors.New("已有更新任务正在运行")

func acquire(name string) (func(), error) {
	d, e := root()
	if e != nil {
		return nil, e
	}
	p, e := windows.UTF16PtrFromString(filepath.Join(d, name+".lock"))
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(e, windows.ERROR_SHARING_VIOLATION) {
		return nil, ErrBusy
	}
	if e != nil {
		return nil, errors.New("无法打开更新锁文件")
	}
	return func() { windows.CloseHandle(h) }, nil
}

type cache struct {
	Checked  time.Time
	Raw, Sig []byte
}

func Check(parent context.Context, manual bool) (Manifest, error) {
	unlock, e := acquire("check")
	if e != nil {
		return Manifest{}, e
	}
	defer unlock()
	d, _ := root()
	p := filepath.Join(d, "latest.cache")
	var c cache
	if b, e := os.ReadFile(p); e == nil && json.Unmarshal(b, &c) == nil && !manual && time.Since(c.Checked) >= 0 && time.Since(c.Checked) < 24*time.Hour {
		if m, err := Verify(c.Raw, c.Sig); err == nil {
			return m, nil
		}
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	var raw, sig bytes.Buffer
	if e = fetch(ctx, Site+"latest.json", 32768, &raw); e == nil {
		e = fetch(ctx, Site+"latest.json.sig", 64, &sig)
	}
	if e != nil {
		return Manifest{}, e
	}
	c = cache{time.Now(), raw.Bytes(), sig.Bytes()}
	m, err := Verify(c.Raw, c.Sig)
	if err != nil {
		return Manifest{}, err
	}
	b, _ := json.Marshal(c)
	if se := store(p, b); se != nil {
		return Manifest{}, se
	}
	return m, nil
}

type State struct {
	Stage   string
	Version string
	Updated time.Time
	Message string
}

func Status(target string) State {
	if !ValidClient(target) {
		return State{Stage: "unknown"}
	}
	d, e := updateDir()
	if e != nil {
		return State{Stage: "unknown"}
	}
	b, _ := os.ReadFile(filepath.Join(d, target+".json"))
	var s State
	if json.Unmarshal(b, &s) != nil {
		return State{Stage: "idle"}
	}
	if (s.Stage == "downloading" || s.Stage == "installing") && time.Since(s.Updated) > 10*time.Minute {
		s.Stage = "interrupted"
	}
	return s
}
func Install(ctx context.Context, target, arch, current string, m Manifest) error {
	if !ValidClient(target) || !Newer(m.Version, current) {
		return errors.New("未检测到适用的新版本")
	}
	unlock, e := acquire("apply")
	if e != nil {
		return e
	}
	defer unlock()
	d, _ := root()
	save := func(stage, msg string) error {
		b, _ := json.Marshal(State{stage, m.Version, time.Now(), msg})
		return store(filepath.Join(d, target+".json"), b)
	}
	_, e = Apply(ctx, m, target, arch, false, func(s string) { save(s, "") })
	if e != nil {
		save("failed", e.Error())
		return e
	}
	if err := save("restart_required", ""); err != nil {
		return errors.New("升级已完成，但状态未能保存。请重启客户端后核实版本。")
	}
	return nil
}

// LockPrompt serializes automatic and manual confirmations across processes.
func LockPrompt(target string) (func(), error) {
	if !ValidClient(target) {
		return nil, errors.New("invalid client")
	}
	return acquire("prompt-" + target)
}

func Snooze(target, version string) error {
	if !ValidClient(target) || !stable.MatchString(version) {
		return errors.New("invalid notice")
	}
	unlock, err := acquire("notice-" + target)
	if err != nil {
		return err
	}
	defer unlock()
	d, err := root()
	if err != nil {
		return err
	}
	return store(filepath.Join(d, target+".notice"), []byte(version))
}

const NoticeInterval = 24 * time.Hour

// Hold LockPrompt through NoticeDelay, the dialog and Snooze. Only Snooze
// records a decision, so an interrupted prompt can be retried immediately.
func NoticeDelay(target, version string) (time.Duration, error) {
	if !ValidClient(target) || !stable.MatchString(version) {
		return 0, errors.New("invalid notice")
	}
	unlock, e := acquire("notice-" + target)
	if e != nil {
		return 0, e
	}
	defer unlock()
	s := Status(target)
	if s.Stage == "downloading" || s.Stage == "installing" {
		return 0, ErrBusy
	}
	if s.Stage == "restart_required" && !Newer(version, s.Version) {
		return NoticeInterval, nil
	}
	d, e := root()
	if e != nil {
		return 0, e
	}
	p := filepath.Join(d, target+".notice")
	info, e := os.Stat(p)
	if os.IsNotExist(e) {
		return 0, nil
	}
	if e != nil {
		return 0, e
	}
	age := time.Since(info.ModTime())
	if age < 0 || age >= NoticeInterval {
		return 0, nil
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return 0, e
	}
	if string(b) != version {
		return 0, nil
	}
	return NoticeInterval - age, nil
}

// Serialize rollback with downloads so an in-flight updater cannot undo it.
func Rollback(target string, apply func() (string, error)) error {
	if !ValidClient(target) {
		return errors.New("invalid client")
	}
	unlock, err := acquire("apply")
	if err != nil {
		return err
	}
	defer unlock()
	version, err := apply()
	if err != nil {
		return err
	}
	d, err := root()
	if err != nil {
		return err
	}
	b, _ := json.Marshal(State{Stage: "restart_required", Version: version, Updated: time.Now()})
	if err = store(filepath.Join(d, target+".json"), b); err != nil {
		return errors.New("回退已经完成，但状态未能保存。请重启客户端后核实版本。")
	}
	return nil
}
