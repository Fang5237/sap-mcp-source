package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// OperationTimeout leaves time for configuration validation after a download.
const OperationTimeout = 7 * time.Minute

var client = &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) > 3 || r.URL.Scheme != "https" || r.URL.User != nil || r.URL.Host != "release-assets.githubusercontent.com" || via[0].URL.Host != "github.com" {
		return &Failure{Code: "UNTRUSTED_URL", Message: "更新地址不受信任"}
	}
	return nil
}}

func fetch(ctx context.Context, url string, max int64, w io.Writer) error {
	delays := []time.Duration{time.Second, 3 * time.Second}
	for attempt := 1; ; attempt++ {
		// A failed response never appends partial metadata to the caller's buffer.
		var body bytes.Buffer
		err := fetchWithIdle(ctx, url, max, &body, "check_manifest", 30*time.Second)
		if err == nil {
			if _, err := body.WriteTo(w); err != nil {
				return &Failure{Stage: "check_manifest", Code: "FILE_WRITE_ERROR", Message: "无法保存下载的更新信息", cause: err, Attempts: attempt}
			}
			return nil
		}
		var f *Failure
		if !errors.As(err, &f) {
			return err
		}
		f.Attempts = attempt
		if !f.Retryable || ctx.Err() != nil || attempt > len(delays) {
			return err
		}
		if err := retryWait(ctx, delays[attempt-1]); err != nil {
			f := transportFailure(ctx, "check_manifest", err)
			f.Attempts = attempt
			return f
		}
	}
}

func retryWait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var errDownloadIdle = errors.New("download idle timeout")

// The same watch covers connection setup, response headers and body reads.
type idleWatch struct {
	mu     sync.Mutex
	timer  *time.Timer
	last   time.Time
	idle   time.Duration
	cancel context.CancelCauseFunc
	stop   bool
}

func watchIdle(idle time.Duration, cancel context.CancelCauseFunc) *idleWatch {
	w := &idleWatch{last: time.Now(), idle: idle, cancel: cancel}
	w.timer = time.AfterFunc(idle, w.expire)
	return w
}
func (w *idleWatch) expire() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stop {
		return
	}
	if left := w.idle - time.Since(w.last); left > 0 {
		w.timer.Reset(left)
		return
	}
	w.stop = true
	w.cancel(errDownloadIdle)
}
func (w *idleWatch) progress() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.stop {
		w.last = time.Now()
		w.timer.Reset(w.idle)
	}
}
func (w *idleWatch) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stop = true
	w.timer.Stop()
}

type progressReader struct {
	io.Reader
	watch *idleWatch
}

func (r progressReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.watch.progress()
	}
	return n, err
}

type trackedWriter struct {
	io.Writer
	err error
}

func (w *trackedWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n < len(p) && err == nil {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.err = err
	}
	return n, err
}

func transportFailure(ctx context.Context, stage string, err error) *Failure {
	f := &Failure{Stage: stage, Code: "NETWORK_ERROR", Retryable: true, Message: "无法连接发布站点，请检查网络", cause: err}
	var supplied *Failure
	if errors.As(err, &supplied) {
		*f = *supplied
		f.Stage = stage
		return f
	}
	switch {
	case errors.Is(context.Cause(ctx), errDownloadIdle):
		f.Code, f.Message = "DOWNLOAD_TIMEOUT", "下载连续 30 秒没有进展，请检查网络"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(ctx.Err(), context.DeadlineExceeded):
		f.Code, f.Message = "DOWNLOAD_TIMEOUT", "下载超时，请检查网络后重试"
	case errors.Is(err, context.Canceled), errors.Is(ctx.Err(), context.Canceled):
		f.Code, f.Message, f.Retryable = "CANCELLED", "操作已取消", false
	default:
		var certificate x509.UnknownAuthorityError
		var invalidCertificate x509.CertificateInvalidError
		var hostname x509.HostnameError
		if errors.As(err, &certificate) || errors.As(err, &invalidCertificate) || errors.As(err, &hostname) {
			f.Code, f.Message, f.Retryable = "TLS_VERIFICATION_FAILED", "发布站点证书校验失败，已停止下载", false
			return f
		}
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			f.Code, f.Message = "DOWNLOAD_TIMEOUT", "下载超时，请检查网络后重试"
		}
	}
	return f
}

func fetchWithIdle(parent context.Context, url string, max int64, w io.Writer, stage string, idle time.Duration) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	watch := watchIdle(idle, cancel)
	defer watch.close()
	req, e := http.NewRequestWithContext(ctx, "GET", url, nil)
	if e != nil {
		return &Failure{Stage: stage, Code: "UNTRUSTED_URL", Message: "更新地址不受信任", cause: e}
	}
	if req.URL.Scheme != "https" || req.URL.User != nil || (req.URL.Host != "github.com" && url != Site+"latest.json" && url != Site+"latest.json.sig") {
		return &Failure{Stage: stage, Code: "UNTRUSTED_URL", Message: "更新地址不受信任"}
	}
	res, e := client.Do(req)
	if e != nil {
		return transportFailure(ctx, stage, e)
	}
	defer res.Body.Close()
	watch.progress()
	if res.StatusCode != http.StatusOK {
		return &Failure{Stage: stage, Code: "HTTP_ERROR", HTTPStatus: res.StatusCode, Retryable: res.StatusCode == 408 || res.StatusCode == 429 || res.StatusCode >= 500 && res.StatusCode <= 599, Message: "发布站点返回异常状态"}
	}
	if res.ContentLength > max {
		return &Failure{Stage: stage, Code: "SIZE_MISMATCH", ExpectedBytes: max, ActualBytes: res.ContentLength, hasSize: true, Message: "发布文件大小超出预期，已停止安装"}
	}
	writer := &trackedWriter{Writer: w}
	n, e := io.Copy(writer, io.LimitReader(progressReader{res.Body, watch}, max+1))
	if writer.err != nil {
		return &Failure{Stage: stage, Code: "FILE_WRITE_ERROR", ExpectedBytes: max, ActualBytes: n, hasSize: true, Message: "下载文件写入失败，请检查磁盘空间和目录权限", cause: writer.err}
	}
	if e != nil {
		f := transportFailure(ctx, stage, e)
		if f.Code == "NETWORK_ERROR" {
			f.Code, f.Message = "DOWNLOAD_INTERRUPTED", "下载传输中断，请检查网络后重试"
		}
		f.ExpectedBytes, f.ActualBytes, f.hasSize = max, n, true
		return f
	}
	if n > max {
		return &Failure{Stage: stage, Code: "SIZE_MISMATCH", ExpectedBytes: max, ActualBytes: n, hasSize: true, Message: "下载文件大小超出预期，已停止安装"}
	}
	if ctx.Err() != nil {
		return transportFailure(ctx, stage, ctx.Err())
	}
	return nil
}

type downloadPolicy struct {
	budget time.Duration
	idle   time.Duration
	delays []time.Duration
}

func download(ctx context.Context, m Manifest, dir string) (string, error) {
	return downloadWithPolicy(ctx, m, dir, downloadPolicy{6 * time.Minute, 30 * time.Second, []time.Duration{time.Second, 3 * time.Second}})
}

func downloadWithPolicy(parent context.Context, m Manifest, dir string, policy downloadPolicy) (string, error) {
	ctx, cancel := context.WithTimeout(parent, policy.budget)
	defer cancel()
	var last error
	for attempt := 1; attempt <= len(policy.delays)+1; attempt++ {
		if ctx.Err() != nil {
			f := transportFailure(ctx, "download_center", ctx.Err())
			if last != nil {
				f.Attempts = attempt - 1
			}
			return "", f
		}
		path, err := downloadAttempt(ctx, m, dir, policy.idle)
		if err == nil {
			return path, nil
		}
		var failure *Failure
		if errors.As(err, &failure) {
			failure.Attempts = attempt
		}
		if failure == nil || !failure.Retryable || ctx.Err() != nil || attempt > len(policy.delays) {
			return "", err
		}
		last = err
		if err := retryWait(ctx, policy.delays[attempt-1]); err != nil {
			failure = transportFailure(ctx, "download_center", err)
			failure.Attempts = attempt
			return "", failure
		}
	}
	return "", last
}

func downloadAttempt(ctx context.Context, m Manifest, dir string, idle time.Duration) (path string, result error) {
	f, e := os.CreateTemp(dir, "SAP-MCP-*.exe")
	if e != nil {
		return "", &Failure{Stage: "download_center", Code: "FILE_CREATE_ERROR", Message: "无法创建下载文件，请检查磁盘空间和目录权限", cause: e}
	}
	defer func() {
		if result != nil {
			if err := os.Remove(f.Name()); err != nil && !os.IsNotExist(err) {
				result = &Failure{Stage: "download_center", Code: "FILE_CLEANUP_FAILED", Message: "下载失败且临时文件无法清理，请检查目录权限", cause: errors.Join(result, err)}
			}
		}
	}()
	hash := sha256.New()
	e = fetchWithIdle(ctx, m.URL, m.Size, io.MultiWriter(f, hash), "download_center", idle)
	pos, pe := f.Seek(0, io.SeekCurrent)
	ce := f.Close()
	if e != nil {
		return "", e
	}
	if pe != nil || ce != nil {
		return "", &Failure{Stage: "download_center", Code: "FILE_WRITE_ERROR", Message: "下载文件写入失败，请检查磁盘空间和目录权限", cause: errors.Join(pe, ce)}
	}
	if pos != m.Size {
		return "", &Failure{Stage: "download_center", Code: "DOWNLOAD_INTERRUPTED", ExpectedBytes: m.Size, ActualBytes: pos, hasSize: true, Retryable: true, Message: "下载文件不完整，请检查网络后重试"}
	}
	if hex.EncodeToString(hash.Sum(nil)) != m.SHA256 {
		return "", &Failure{Stage: "verify_center", Code: "HASH_MISMATCH", ExpectedBytes: m.Size, ActualBytes: pos, hasSize: true, Message: "完整管理中心的 SHA-256 校验失败，已停止安装"}
	}
	return f.Name(), nil
}
