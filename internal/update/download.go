package update

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

func store(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), "state-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}

// Receipt is returned only after the center verified its committed registration.
type Receipt struct {
	Installed string `json:"installed_version"`
	Arch      string `json:"arch"`
	Repaired  bool   `json:"repaired"`
}

// Run the verified new center in its own process. No shell or user-supplied flags.
func Apply(ctx context.Context, m Manifest, target, arch string, initial bool, progress func(string)) (Receipt, error) {
	if !ValidClient(target) || !(arch == "amd64" || arch == "386" || arch == "auto") {
		return Receipt{}, errors.New("请选择客户端和 SAP GUI 位数")
	}
	if !stable.MatchString(m.Version) || m.URL != Asset(m.Version) || m.Size <= 0 || m.Size > MaxSize {
		return Receipt{}, errors.New("安装清单无效")
	}
	if initial {
		unlock, err := acquire("apply")
		if err != nil {
			return Receipt{}, err
		}
		defer unlock()
	}
	dir, e := os.MkdirTemp("", "sap-release-*")
	if e != nil {
		return Receipt{}, &Failure{Stage: "download_center", Code: "FILE_CREATE_ERROR", Message: "无法创建下载目录，请检查磁盘空间和目录权限。", cause: e}
	}
	defer os.RemoveAll(dir)
	progress("downloading")
	path, e := download(ctx, m, dir)
	if e != nil {
		return Receipt{}, e
	}
	if err := ctx.Err(); err != nil {
		return Receipt{}, transportFailure(ctx, "download_center", err)
	}
	progress("installing")
	action := "apply-update"
	if initial {
		action = "install-new"
	}
	args := []string{action, "--client", target, "--arch", arch, "--json"}
	if !initial {
		args = append(args, "--confirm", m.Version)
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	result, e := cmd.Output()
	return centerResult(result, e, target, arch, m.Version)
}
func centerResult(data []byte, runErr error, target, arch, version string) (Receipt, error) {
	var r struct {
		Receipt
		OK                           bool
		Client, Status, Error, Stage string
		Code                         string `json:"error_code"`
		Retryable                    bool
		Restart                      bool `json:"restart_required"`
	}
	if runErr != nil && len(data) == 0 {
		return Receipt{}, &Failure{Stage: "install", Code: "CENTER_START_FAILED", Message: "无法启动或运行管理中心，请检查系统提示并核对安装状态。", cause: runErr}
	}
	if json.Unmarshal(data, &r) != nil || r.Client != target {
		return Receipt{}, &Failure{Stage: "verify_installation", Code: "CENTER_RESULT_INVALID", Message: "管理中心返回结果无效，请核对安装状态"}
	}
	if runErr == nil && r.OK && r.Restart && r.Status == "restart_required" && r.Installed == version && (r.Arch == "386" || r.Arch == "amd64") && (arch == "auto" || r.Arch == arch) && (!r.Repaired || target == "workbuddy") {
		return r.Receipt, nil
	}
	if !r.OK && len(r.Error) > 0 && len(r.Error) < 2048 {
		if r.Stage == "" {
			r.Stage = "install"
		}
		if r.Code == "" {
			r.Code = "INSTALL_FAILED"
		}
		return Receipt{}, &Failure{Stage: r.Stage, Code: r.Code, Message: r.Error, Retryable: r.Retryable}
	}
	return Receipt{}, &Failure{Stage: "verify_installation", Code: "INSTALL_VERIFICATION_FAILED", Message: "安装验证失败，请检查管理中心"}
}
func ValidClient(s string) bool {
	switch s {
	case "workbuddy", "codex", "claude", "claude-desktop":
		return true
	}
	return false
}
