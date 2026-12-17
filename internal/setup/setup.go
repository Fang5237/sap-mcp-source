package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"sap-gui-stable/internal/update"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"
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

// Desktop is opt-in and has its own version history. Existing all/auto
// selections and Claude Code permission storage must remain unchanged.
const DesktopClient = "claude-desktop"

func Desktop() (Environment, error) {
	localDir, roaming := os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA")
	if !filepath.IsAbs(localDir) || !filepath.IsAbs(roaming) {
		return Environment{}, errors.New("未找到个人配置目录")
	}
	return Environment{Root: filepath.Join(localDir, "SAPGUIStable", "desktop"), Files: map[string]string{DesktopClient: filepath.Join(roaming, "Claude", "claude_desktop_config.json")}}, nil
}
func (env Environment) clients() []string {
	if len(env.Files) == 1 && env.Files[DesktopClient] != "" {
		return []string{DesktopClient}
	}
	return Clients
}
func exists(p string) bool { s, e := os.Stat(p); return e == nil && !s.IsDir() }
func (env Environment) Detected() []string {
	var list []string
	for _, name := range env.clients() {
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
func intact(p string) bool { return verifyFile(context.Background(), p) }

type verificationKey struct{}

func WithVerificationLog(ctx context.Context, record func(int64, time.Duration, bool)) context.Context {
	return context.WithValue(ctx, verificationKey{}, record)
}
func verifyFile(parent context.Context, p string) bool {
	return verifyWithStat(parent, p, os.Stat)
}

func verifyWithStat(parent context.Context, p string, statPath func(string) (os.FileInfo, error)) (ok bool) {
	start := time.Now()
	var n int64
	if log, yes := parent.Value(verificationKey{}).(func(int64, time.Duration, bool)); yes {
		defer func() { log(n, time.Since(start), ok) }()
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	if !launchablePath(p) || ctx.Err() != nil {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() == 0 {
		return false
	}
	sum := sha256.New()
	buf := make([]byte, 64<<10)
	for ctx.Err() == nil {
		size, e := f.Read(buf)
		if size > 0 {
			sum.Write(buf[:size])
			n += int64(size)
		}
		if e == io.EOF {
			break
		}
		if e != nil || size == 0 {
			return false
		}
	}
	// Do not start another potentially blocking filesystem call after cancellation.
	if ctx.Err() != nil || n != before.Size() {
		return false
	}
	after, err := statPath(p)
	return err == nil && ctx.Err() == nil && n == before.Size() && n == after.Size() && os.SameFile(before, after) && before.ModTime().Equal(after.ModTime()) && strings.HasSuffix(filepath.Base(filepath.Dir(p)), "-"+hex.EncodeToString(sum.Sum(nil)[:8]))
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
			if !slices.Contains(env.clients(), name) || len(entries) == 0 {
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
	return env.run(action, clients, source, publishAll, nil)
}
func lockSetup() (func(), error) {
	name, _ := windows.UTF16PtrFromString("Local\\SAPGUIStable.Setup")
	h, e := windows.CreateMutex(nil, false, name)
	if h != 0 && e != nil {
		windows.CloseHandle(h)
	}
	if e != nil {
		return nil, errors.New("安装程序正在运行，请稍后重试")
	}
	return func() { windows.CloseHandle(h) }, nil
}
func (env Environment) run(action string, clients []string, source string, publishAll func(string, []change) error, job *upgrade) (string, error) {
	release, e := lockSetup()
	if e != nil {
		return "", e
	}
	defer release()
	if job != nil && job.initial {
		if action != "install" || len(clients) != 1 {
			return "", invalid
		}
		if e = env.checkPending(); e != nil {
			return "", e
		}
	} else if e = env.resume(); e != nil {
		return "", e
	}
	var snap snapshot
	if job != nil {
		snap.states, snap.raw, e = env.load()
		if e != nil {
			return "", recordError
		}
		snap.files = make(map[string][]byte)
		for _, client := range clients {
			file, ok := env.Files[client]
			if !ok {
				return "", invalid
			}
			snap.files[client], e = read(file)
			if e != nil {
				return "", e
			}
		}
	} else {
		snap, e = env.inspect()
		if e != nil {
			return "", e
		}
		if err := snap.checkAction(context.Background(), action, clients); err != nil {
			return "", err
		}
	}
	states, raw := snap.states, snap.raw
	var target string
	var binary []byte
	if action == "install" {
		if job != nil {
			binary = job.binary
		} else {
			binary, e = os.ReadFile(source)
		}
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
			if job != nil {
				if job.initial {
					state, err := env.installation(context.Background(), client, states, snap.files[client])
					if err != nil {
						return "", err
					}
					if state.Status == "installed" {
						return "", installationError("ALREADY_INSTALLED", "当前客户端已安装 SAP MCP，请检查更新。")
					}
					if state.Repairable {
						if semver.Compare("v"+sap.Version, "v"+state.Version) < 0 {
							return "", installationError("DOWNGRADE_BLOCKED", "现有安装记录的版本高于安装包，请使用最新安装程序。")
						}
						if job.arch != state.Arch {
							return "", installationError("ARCH_MISMATCH", "恢复所选 SAP GUI 位数与原安装不一致，请通过管理中心确认后再试。")
						}
						job.repaired = true
					}
					// Recovery preserves the previous executable and its history.
					if prev != target {
						entries = append(entries, target)
					}
				} else {
					for _, p := range entries {
						unused[p] = true
					}
					entries = []string{target}
				}
				if job.online {
					if prev == "" || !intact(prev) || archOf(prev) != job.arch || !update.Newer(sap.Version, versionOf(prev)) {
						return "", errors.New("升级版本或安装记录不匹配")
					}
					if same, err := edit(client, snap.files[client], prev, prev); err != nil || !bytes.Equal(same, snap.files[client]) {
						return "", conflict
					}
					entries = []string{prev, target}
				}
			} else if prev != target {
				entries = append(entries, target)
			}
		case "rollback":
			if len(entries) < 2 {
				return "", fmt.Errorf("%s 没有上一版本。如需移除首次安装，请选择卸载（uninstall）", client)
			}
			unused[prev] = true
			entries = entries[:len(entries)-1]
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
		var after []byte
		if job != nil && !job.online && !job.initial && action == "install" {
			after, e = env.migrate(client, before, prev, target, unused, job)
		} else {
			after, e = edit(client, before, prev, current(entries))
		}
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
	if job != nil {
		publishAll = func(_ string, changes []change) error { return env.commitUpgrade(changes, target, clients, job) }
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
		if job != nil && !env.disposable(p) {
			if exists(p) {
				job.warn("旧程序仍被引用或无法确认归属，已保留。")
			}
			continue
		}
		if env.pathValid(p) {
			if err := os.Remove(p); err == nil {
				os.Remove(filepath.Dir(p))
			} else if !os.IsNotExist(err) {
				if job != nil {
					job.warn("旧程序正在使用或无法删除，已保留。")
				}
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
	states   history
	raw      []byte
	files    map[string][]byte
	issues   map[string]error
	verified map[string]bool
}

func (env Environment) inspect() (snapshot, error) { return env.inspectContext(context.Background()) }
func (env Environment) inspectContext(ctx context.Context) (snapshot, error) {
	h, raw, err := env.load()
	if err != nil {
		return snapshot{}, recordError
	}
	s := snapshot{h, raw, make(map[string][]byte), make(map[string]error), make(map[string]bool)}
	for _, name := range env.clients() {
		if ctx.Err() != nil {
			return snapshot{}, ctx.Err()
		}
		b, err := read(env.Files[name])
		s.files[name] = b
		target := current(h[name])
		if target != "" {
			if _, ok := s.verified[target]; !ok {
				s.verified[target] = verifyFile(ctx, target)
			}
		}
		if ctx.Err() != nil {
			return snapshot{}, ctx.Err()
		}
		// Reapplying the recorded entry in memory must leave the bytes unchanged.
		// Without history, edit rejects orphaned or unmanaged same-name entries.
		next, editErr := edit(name, b, target, target)
		if err != nil || editErr != nil || !bytes.Equal(b, next) {
			s.issues[name] = fmt.Errorf("%s: 配置或程序异常，无法核对配置与安装记录。%s", name, stopAdvice)
		} else if target != "" && !s.verified[target] {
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
	return path != "" && s.verified[path]
}

const restoreWorkBuddy = "WorkBuddy 中缺少 SAP 智能助手。请退出 WorkBuddy，仅勾选 WorkBuddy，再点「安装 / 修复」。"

func (s snapshot) checkAction(ctx context.Context, action string, names []string) error {
	if s.removedWorkBuddy() {
		if action == "install" && len(names) == 1 && names[0] == "workbuddy" {
			return nil
		}
		return errors.New(restoreWorkBuddy)
	}
	if err := s.conflict(); err != nil {
		return err
	}
	if action == "rollback" {
		for _, name := range names {
			history := s.states[name]
			if len(history) < 2 {
				return fmt.Errorf("%s 没有上一版本。如需移除首次安装，请选择卸载（uninstall）", name)
			}
			path := history[len(history)-2]
			if _, ok := s.verified[path]; !ok {
				s.verified[path] = verifyFile(ctx, path)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if !s.verified[path] {
				return errors.New("旧版程序缺失、内容损坏或路径过长，请检查后再回滚")
			}
		}
	}
	return nil
}

func (env Environment) CheckAction(action string, names []string) error {
	return env.CheckActionContext(context.Background(), action, names)
}
func (env Environment) CheckActionContext(ctx context.Context, action string, names []string) error {
	s, err := env.inspectContext(ctx)
	if err != nil {
		return err
	}
	return s.checkAction(ctx, action, names)
}

func (s snapshot) conflict() error {
	if err := s.issues[DesktopClient]; err != nil && err != missingProgram {
		return err
	}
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
