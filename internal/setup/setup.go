package setup

import (
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"os"
	"os/exec"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"slices"
	"strings"
)

var Clients = []string{"codex", "workbuddy", "claude"}

type Environment struct {
	Root  string
	Files map[string]string
}

func local(path, defaultPath string) string {
	if v := os.Getenv(path); filepath.IsAbs(v) {
		return v
	}
	return defaultPath
}
func User() (Environment, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return Environment{}, e
	}
	app := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(app) {
		return Environment{}, errors.New("未找到 LOCALAPPDATA")
	}
	cfg := local("CLAUDE_CONFIG_DIR", home)
	return Environment{Root: filepath.Join(app, "SAPGUIStable"), Files: map[string]string{
		"codex":     filepath.Join(local("CODEX_HOME", filepath.Join(home, ".codex")), "config.toml"),
		"workbuddy": filepath.Join(home, ".workbuddy", "mcp.json"),
		"claude":    filepath.Join(cfg, ".claude.json"),
	}}, nil
}
func exists(p string) bool { s, e := os.Stat(p); return e == nil && !s.IsDir() }
func (env Environment) Detected() []string {
	var list []string
	for _, name := range Clients {
		_, err := exec.LookPath(name)
		if err == nil || exists(env.Files[name]) || name == "workbuddy" && exists(filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "WorkBuddy", "WorkBuddy.exe")) {
			list = append(list, name)
		}
	}
	return list
}
func archOf(file string) string {
	f, e := pe.Open(file)
	if e != nil {
		return ""
	}
	defer f.Close()
	switch f.Machine {
	case pe.IMAGE_FILE_MACHINE_I386:
		return "386"
	case pe.IMAGE_FILE_MACHINE_AMD64:
		return "amd64"
	}
	return ""
}
func ArchLabel(arch string) string {
	switch arch {
	case "386":
		return "32 位（386）"
	case "amd64":
		return "64 位（amd64）"
	default:
		return "无法确定，请核对 SAP GUI 位数"
	}
}

// Conflicting installations cannot tell us which SAP GUI an employee uses.
func resolveArch(files []string, inspect func(string) string) string {
	var found string
	for _, file := range files {
		if arch := inspect(file); arch != "" {
			if found != "" && found != arch {
				return ""
			}
			found = arch
		}
	}
	return found
}

func DetectArch() string {
	var files []string
	for _, flag := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
		k, e := registry.OpenKey(registry.LOCAL_MACHINE, "SOFTWARE\\SAP\\SAP Shared", registry.QUERY_VALUE|flag)
		if e != nil {
			continue
		}
		dir, _, e := k.GetStringValue("SAPsysdir")
		k.Close()
		if e == nil && filepath.IsAbs(dir) {
			files = append(files, filepath.Join(dir, "sapfewse.ocx"))
		}
	}
	for _, v := range []string{"ProgramW6432", "ProgramFiles(x86)", "ProgramFiles"} {
		dir := os.Getenv(v)
		if filepath.IsAbs(dir) {
			files = append(files, filepath.Join(dir, "SAP", "FrontEnd", "SAPgui", "saplogon.exe"))
		}
	}
	return resolveArch(files, archOf)
}

type history map[string][]string

func current(h []string) string {
	if len(h) == 0 {
		return ""
	}
	return h[len(h)-1]
}
func (env Environment) pathValid(p string) bool {
	dir := filepath.Base(filepath.Dir(p))
	i := strings.LastIndexByte(dir, '-')
	if i < 1 {
		return false
	}
	digest := dir[i+1:]
	if len(digest) != 16 {
		return false
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return false
	}
	return p != "" && filepath.Base(p) == sap.Name+".exe" && filepath.Dir(filepath.Dir(p)) == filepath.Join(env.Root, "versions") && filepath.Clean(p) == p
}
func intact(p string) bool {
	if !launchablePath(p) {
		return false
	}
	b, err := os.ReadFile(p)
	if err != nil || len(b) == 0 {
		return false
	}
	sum := sha256.Sum256(b)
	return strings.HasSuffix(filepath.Base(filepath.Dir(p)), "-"+hex.EncodeToString(sum[:8]))
}

// Clients may launch through CreateProcess with a nil application name.
// Its executable token must fit MAX_PATH including the UTF-16 terminator.
func launchablePath(path string) bool {
	units, err := windows.UTF16FromString(path)
	return err == nil && len(units) <= windows.MAX_PATH
}
func (env Environment) load() (history, []byte, error) {
	raw, e := read(filepath.Join(env.Root, "state.json"))
	if e != nil {
		return nil, nil, e
	}
	h := history{}
	if raw != nil {
		if _, err := object(raw); err != nil || json.Unmarshal(raw, &h) != nil || h == nil {
			return nil, nil, invalid
		}
		for name, entries := range h {
			if !slices.Contains(Clients, name) || len(entries) == 0 {
				return nil, nil, invalid
			}
			for _, p := range entries {
				if !env.pathValid(p) {
					return nil, nil, invalid
				}
			}
		}
	}
	return h, raw, nil
}

func (env Environment) Apply(action string, clients []string, source string) (string, error) {
	return env.apply(action, clients, source, transact)
}
func (env Environment) apply(action string, clients []string, source string, publishAll func(string, []change) error) (string, error) {
	name, _ := windows.UTF16PtrFromString("Local\\SAPGUIStable.Setup")
	h, e := windows.CreateMutex(nil, false, name)
	if h != 0 {
		defer windows.CloseHandle(h)
	}
	if e != nil {
		return "", errors.New("安装程序正在运行，请稍后重试")
	}
	snap, e := env.inspect()
	if e != nil {
		return "", e
	}
	if err := snap.checkAction(action, clients); err != nil {
		return "", err
	}
	states, raw := snap.states, snap.raw
	var target string
	var binary []byte
	if action == "install" {
		binary, e = os.ReadFile(source)
		if e != nil {
			if errors.Is(e, os.ErrNotExist) {
				return "", fmt.Errorf("安装包缺少服务程序，请重新完整解压 ZIP 后再试: %w", e)
			}
			return "", e
		}
		if len(binary) == 0 {
			return "", errors.New("安装包中的程序为空，请重新解压完整安装包")
		}
		sum := sha256.Sum256(binary)
		target = filepath.Join(env.Root, "versions", fmt.Sprintf("%s-%x", sap.Version, sum[:8]), sap.Name+".exe")
		if !launchablePath(target) {
			return "", errors.New("程序安装路径过长，客户端可能无法启动。请联系 IT 检查当前用户的 LOCALAPPDATA 路径")
		}
	}
	var changes []change
	unused := map[string]bool{}
	if len(clients) == 0 {
		return "", errors.New("请指定要配置的客户端")
	}
	for _, client := range clients {
		file, ok := env.Files[client]
		if !ok {
			return "", errors.New("未知的客户端")
		}
		entries := states[client]
		prev := current(entries)
		switch action {
		case "install":
			if prev != target {
				entries = append(entries, target)
			}
		case "rollback":
			if len(entries) < 2 {
				return "", fmt.Errorf("%s 没有上一版本。如需移除首次安装，请选择卸载（uninstall）", client)
			}
			unused[prev] = true
			entries = entries[:len(entries)-1]
			if !intact(current(entries)) {
				return "", errors.New("旧版程序缺失、内容损坏或路径过长，请检查后再回滚")
			}
		case "uninstall":
			if prev == "" {
				continue
			}
			for _, p := range entries {
				unused[p] = true
			}
			entries = nil
		default:
			return "", errors.New("未知安装操作")
		}
		before := snap.files[client]
		after, e := edit(client, before, prev, current(entries))
		if e != nil {
			return "", fmt.Errorf("%s: %w", client, e)
		}
		if !bytes.Equal(before, after) {
			changes = append(changes, change{client, file, before, after})
		}
		if len(entries) > 0 {
			states[client] = entries
		} else {
			delete(states, client)
		}
	}
	if target != "" {
		b, e := read(target)
		if e != nil {
			return "", e
		}
		if b == nil {
			// Publish first, then remove this new binary if any config or state write fails.
			changes = append([]change{{"program", target, nil, binary}}, changes...)
		} else if !bytes.Equal(b, binary) {
			return "", errors.New("安装目录中有同名但内容不同的程序，已停止")
		}
	}
	encoded, _ := json.MarshalIndent(states, "", "  ")
	if !bytes.Equal(encoded, raw) {
		changes = append(changes, change{"state", filepath.Join(env.Root, "state.json"), raw, encoded})
	}
	if e := publishAll(env.Root, changes); e != nil {
		return "", e
	}
	for _, entries := range states {
		for _, p := range entries {
			delete(unused, p)
		}
	}
	for p := range unused {
		if env.pathValid(p) {
			if err := os.Remove(p); err == nil {
				os.Remove(filepath.Dir(p))
			} else if !os.IsNotExist(err) {
				fmt.Fprintln(os.Stderr, "旧版本正在使用，配置已更新，文件暂时保留。")
			}
		}
	}
	return target, nil
}

const stopAdvice = "请停止操作，保留配置并联系 IT。"

var recordError = errors.New("安装记录异常。" + stopAdvice)
var missingProgram = errors.New("配置或程序异常，程序缺失。请退出客户端后点「安装 / 修复」。")

// Clients share state and may share a binary. An unselected client could
// still point at a version scheduled for deletion after a partial upgrade.
type snapshot struct {
	states history
	raw    []byte
	files  map[string][]byte
	issues map[string]error
}

func (env Environment) inspect() (snapshot, error) {
	h, raw, err := env.load()
	if err != nil {
		return snapshot{}, recordError
	}
	s := snapshot{h, raw, make(map[string][]byte), make(map[string]error)}
	for _, name := range Clients {
		b, err := read(env.Files[name])
		s.files[name] = b
		target := current(h[name])
		// Reapplying the recorded entry in memory must leave the bytes unchanged.
		// Without history, edit rejects orphaned or unmanaged same-name entries.
		next, editErr := edit(name, b, target, target)
		if err != nil || editErr != nil || !bytes.Equal(b, next) {
			s.issues[name] = fmt.Errorf("%s: 配置或程序异常，无法核对配置与安装记录。%s", name, stopAdvice)
		} else if target != "" && !intact(target) {
			if _, e := os.Stat(target); os.IsNotExist(e) {
				s.issues[name] = missingProgram
			} else {
				s.issues[name] = fmt.Errorf("%s: 配置或程序异常，无法验证程序。%s", name, stopAdvice)
			}
		}
	}
	return s, nil
}

// Only a single-client reinstall can restore a removed WorkBuddy entry.
// A missing file, a modified entry or another inconsistent client may
// indicate interrupted publication and must still stop maintenance.
func (s snapshot) removedWorkBuddy() bool {
	const name = "workbuddy"
	if len(s.issues) != 1 || s.issues[name] == nil || s.issues[name] == missingProgram {
		return false
	}
	root, err := object(bytes.TrimPrefix(s.files[name], []byte{0xef, 0xbb, 0xbf}))
	if err != nil {
		return false
	}
	servers, err := object(root["mcpServers"])
	if err != nil {
		return false
	}
	for k := range servers {
		if strings.EqualFold(k, sap.Name) {
			return false
		}
	}
	path := current(s.states[name])
	return path != "" && intact(path)
}

const restoreWorkBuddy = "WorkBuddy 中缺少 SAP 智能助手。请退出 WorkBuddy，仅勾选 WorkBuddy，再点「安装 / 修复」。"

func (s snapshot) checkAction(action string, names []string) error {
	if s.removedWorkBuddy() {
		if action == "install" && len(names) == 1 && names[0] == "workbuddy" {
			return nil
		}
		return errors.New(restoreWorkBuddy)
	}
	return s.conflict()
}

func (env Environment) CheckAction(action string, names []string) error {
	s, err := env.inspect()
	if err != nil {
		return err
	}
	return s.checkAction(action, names)
}

func (s snapshot) conflict() error {
	for _, name := range Clients {
		if e := s.issues[name]; e != nil && e != missingProgram {
			return e
		}
	}
	return nil
}
func (env Environment) CheckMaintenance() error {
	s, err := env.inspect()
	if err != nil {
		return err
	}
	return s.conflict()
}
func (env Environment) Status(names []string) error {
	s, err := env.inspect()
	if err != nil {
		return err
	}
	if s.removedWorkBuddy() && (len(names) == 0 || slices.Contains(names, "workbuddy")) {
		return errors.New(restoreWorkBuddy)
	}
	if len(names) == 0 {
		return s.conflict()
	}
	for _, client := range names {
		if e := s.issues[client]; e != nil {
			if blocked := s.conflict(); blocked != nil {
				return blocked
			}
			return fmt.Errorf("%s: %w", client, e)
		}
		if target := current(s.states[client]); target != "" {
			fmt.Println(client, "配置正常", target)
		} else {
			fmt.Println(client, "未安装")
		}
	}
	return nil
}
