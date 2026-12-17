package setup

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"errors"
	"os"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"strings"

	"golang.org/x/mod/semver"
	"golang.org/x/sys/windows"
)

// Installation describes the selected client's registration without changing it.
type Installation struct {
	Status     string `json:"status"`
	Version    string `json:"installed_version,omitempty"`
	Arch       string `json:"arch,omitempty"`
	Repairable bool   `json:"repairable"`
}

// InstallationError gives automation a stable failure code without exposing
// configuration contents or local paths in its user-facing message.
type InstallationError struct {
	Code    string
	Message string
}

func (e *InstallationError) Error() string { return e.Message }

var ErrRegistrationMissing = &InstallationError{
	Code: "REGISTRATION_MISSING", Message: "检测到以前安装的 SAP MCP，但 WorkBuddy 配置已丢失。请重新运行安装引导程序自动恢复。",
}

func installationError(code, message string) error {
	return &InstallationError{Code: code, Message: message}
}

func (env Environment) Preflight(name string) (Installation, error) {
	return env.PreflightContext(context.Background(), name)
}

// PreflightContext is read-only, including when it finds an interrupted
// transaction. Actual recovery remains serialized by the installation lock.
func (env Environment) PreflightContext(ctx context.Context, name string) (Installation, error) {
	unlock, err := lockSetup()
	if err != nil {
		return Installation{}, installationError("INSTALL_BUSY", "已有安装或配置操作正在运行，请稍后重试。")
	}
	defer unlock()
	if err := env.checkPending(); err != nil {
		return Installation{}, err
	}
	h, _, err := env.load()
	if err != nil {
		return Installation{}, installationError("HISTORY_INVALID", "安装记录异常，已保留现有配置，请通过管理中心检查。")
	}
	path, found := env.Files[name]
	if !found || path == "" {
		return Installation{}, installationError("CLIENT_INVALID", "请选择一个受支持的客户端。")
	}
	data, err := read(path)
	if err != nil {
		return Installation{}, installationError("CONFIG_UNREADABLE", "无法读取客户端配置，请检查当前用户的目录访问权限。")
	}
	return env.installation(ctx, name, h, data)
}

func (env Environment) checkPending() error {
	if _, err := os.Lstat(env.journal()); err == nil {
		return installationError("RECOVERY_REQUIRED", "检测到未完成的安装事务。请打开管理中心完成恢复后再试。")
	} else if !errors.Is(err, os.ErrNotExist) {
		return installationError("HISTORY_UNREADABLE", "无法读取安装记录，请检查当前用户的目录访问权限。")
	}
	return nil
}

func (env Environment) installation(ctx context.Context, name string, h history, data []byte) (Installation, error) {
	if err := ctx.Err(); err != nil {
		return Installation{}, err
	}
	p := current(h[name])
	state := Installation{Status: "not_installed"}
	if p != "" {
		state.Version = versionOf(p)
		if ordinaryProgramPath(p) {
			state.Arch = archOf(p)
		}
		if semver.Canonical("v"+state.Version) != "v"+state.Version || (state.Arch != "386" && state.Arch != "amd64") || !verifyFile(ctx, p) {
			if err := ctx.Err(); err != nil {
				return state, err
			}
			return state, installationError("PROGRAM_INVALID", "以前安装的 SAP MCP 程序缺失或校验失败，请通过管理中心检查。")
		}
	}
	missing, err := env.registrationAbsent(name, data)
	if err != nil {
		return state, err
	}
	if p == "" {
		if !missing {
			return state, installationError("CONFIG_CONFLICT", "发现没有安装记录的 SAP MCP 配置，已保留原配置，请检查后再试。")
		}
		return state, nil
	}
	if missing {
		if name != "workbuddy" {
			return state, installationError("REGISTRATION_MISSING", "安装记录与客户端配置不一致，请通过管理中心检查。")
		}
		// Check identity without executing the previous binary.
		info, err := buildinfo.ReadFile(p)
		if err != nil || info.Path != "sap-gui-stable/cmd/sap-gui-stable" {
			return state, installationError("PROGRAM_INVALID", "无法确认旧程序属于 SAP MCP，已保留原配置，请通过管理中心检查。")
		}
		state.Status, state.Repairable = "repairable", true
		return state, nil
	}
	after, err := edit(name, data, p, p)
	if err != nil || !bytes.Equal(data, after) {
		return state, installationError("CONFIG_CONFLICT", "SAP MCP 配置已被修改，已保留原配置，请检查后再试。")
	}
	state.Status = "installed"
	return state, nil
}

// registrationAbsent accepts a missing or blank WorkBuddy file and a valid
// JSON object without a SAP registration. It never discards an existing entry,
// including case variants and recognized legacy aliases.
func (env Environment) registrationAbsent(name string, data []byte) (bool, error) {
	trimmed := bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if len(trimmed) == 0 || (name == "workbuddy" || name == "codex") && len(bytes.TrimSpace(trimmed)) == 0 {
		return true, nil
	}
	root, servers, err := decodeServers(name, trimmed)
	if err != nil {
		return false, installationError("CONFIG_INVALID", "客户端配置格式异常或包含重复项，已保留原配置，请检查后再试。")
	}
	if name == "workbuddy" {
		for k := range root {
			if k != "mcpServers" && strings.EqualFold(k, "mcpServers") {
				return false, installationError("CONFIG_INVALID", "WorkBuddy 配置中的 mcpServers 大小写不明确，已保留原配置。")
			}
		}
	}
	found := false
	for key, value := range servers {
		entry, _ := value.(map[string]any)
		if key == sap.Name {
			found = true
			continue
		}
		if strings.EqualFold(key, sap.Name) || env.legacy(entry) {
			return false, installationError("CONFIG_CONFLICT", "发现另一个 SAP MCP 注册，已保留原配置，请检查后再试。")
		}
	}
	return !found, nil
}

// A retained program must not resolve through a symlink or junction. Recovery
// only installs into and trusts the ordinary per-user installation tree.
func ordinaryProgramPath(path string) bool {
	for current := path; ; current = filepath.Dir(current) {
		ptr, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return false
		}
		attrs, err := windows.GetFileAttributes(ptr)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
		if filepath.Dir(current) == current {
			return true
		}
	}
}
