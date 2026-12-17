package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

var client = &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
	if len(via) > 3 || r.URL.Scheme != "https" || r.URL.User != nil || r.URL.Host != "release-assets.githubusercontent.com" || via[0].URL.Host != "github.com" {
		return errors.New("更新地址不受信任")
	}
	return nil
}}

func fetch(ctx context.Context, url string, max int64, w io.Writer) error {
	req, e := http.NewRequestWithContext(ctx, "GET", url, nil)
	if e != nil {
		return e
	}
	if req.URL.Scheme != "https" || req.URL.User != nil || (req.URL.Host != "github.com" && url != Site+"latest.json" && url != Site+"latest.json.sig") {
		return errors.New("更新地址不受信任")
	}
	res, e := client.Do(req)
	if e != nil {
		return errors.New("更新站点无法连接，请检查网络")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength > max {
		return errors.New("更新站点文件不可用")
	}
	n, e := io.Copy(w, io.LimitReader(res.Body, max+1))
	if e != nil || n > max {
		return errors.New("更新文件下载失败或超长")
	}
	return nil
}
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
func download(ctx context.Context, m Manifest, dir string) (string, error) {
	f, e := os.CreateTemp(dir, "SAP-MCP-*.exe")
	if e != nil {
		return "", e
	}
	hash := sha256.New()
	e = fetch(ctx, m.URL, m.Size, io.MultiWriter(f, hash))
	pos, pe := f.Seek(0, io.SeekCurrent)
	ce := f.Close()
	if e != nil || pe != nil || ce != nil || pos != m.Size || hex.EncodeToString(hash.Sum(nil)) != m.SHA256 {
		os.Remove(f.Name())
		return "", errors.New("下载失败或安装包校验不通过")
	}
	return f.Name(), nil
}

// Run the verified new center in its own process. No shell or user-supplied flags.
func Apply(ctx context.Context, m Manifest, target, arch string, initial bool, progress func(string)) error {
	if !ValidClient(target) || !(arch == "amd64" || arch == "386" || arch == "auto") {
		return errors.New("请选择客户端和 SAP GUI 位数")
	}
	if !stable.MatchString(m.Version) || m.URL != Asset(m.Version) || m.Size <= 0 || m.Size > MaxSize {
		return errors.New("安装清单无效")
	}
	if initial {
		unlock, err := acquire("apply")
		if err != nil {
			return err
		}
		defer unlock()
	}
	dir, e := os.MkdirTemp("", "sap-release-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	progress("downloading")
	path, e := download(ctx, m, dir)
	if e != nil {
		return e
	}
	if err := ctx.Err(); err != nil {
		return err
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
func centerResult(data []byte, runErr error, target, arch, version string) error {
	var r struct {
		OK                          bool
		Client, Arch, Status, Error string
		Installed                   string `json:"installed_version"`
		Restart                     bool   `json:"restart_required"`
	}
	if json.Unmarshal(data, &r) != nil || r.Client != target {
		return errors.New("管理中心返回结果无效，请核对安装状态")
	}
	if runErr == nil && r.OK && r.Restart && r.Status == "restart_required" && r.Installed == version && (r.Arch == "386" || r.Arch == "amd64") && (arch == "auto" || r.Arch == arch) {
		return nil
	}
	if len(r.Error) > 0 && len(r.Error) < 2048 {
		return errors.New(r.Error)
	}
	return errors.New("安装验证失败，请检查管理中心")
}
func ValidClient(s string) bool {
	switch s {
	case "workbuddy", "codex", "claude", "claude-desktop":
		return true
	}
	return false
}
