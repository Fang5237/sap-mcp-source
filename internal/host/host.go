// Package host supervises a single Windows STA worker per MCP client.
package host

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"sap-gui-stable/internal/sap"
)

type Host struct {
	gate   chan struct{}
	worker *child
	start  func() (*child, error)
}
type child struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	request *json.Encoder
	answer  *json.Decoder
	job     windows.Handle
}

func New() *Host {
	return &Host{gate: make(chan struct{}, 1), start: func() (*child, error) {
		exe, e := os.Executable()
		if e != nil {
			return nil, e
		}
		return launch(exec.Command(exe, "worker"))
	}}
}

func launch(cmd *exec.Cmd) (*child, error) {
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return nil, e
	}
	keep := false
	defer func() {
		if !keep {
			windows.CloseHandle(job)
		}
	}()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if e != nil {
		return nil, e
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	in, e := cmd.StdinPipe()
	if e != nil {
		return nil, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	p, e := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if e == nil {
		e = windows.AssignProcessToJobObject(job, p)
		windows.CloseHandle(p)
	}
	if e != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, e
	}
	keep = true
	return &child{cmd: cmd, job: job, in: in, request: json.NewEncoder(in), answer: json.NewDecoder(out)}, nil
}
func (w *child) stop(graceful bool) {
	if graceful {
		w.in.Close()
	} else {
		w.cmd.Process.Kill()
	}
	done := make(chan struct{})
	go func() { w.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		w.cmd.Process.Kill()
		<-done
	}
	windows.CloseHandle(w.job)
}
func (h *Host) Close() {
	h.gate <- struct{}{}
	defer func() { <-h.gate }()
	if h.worker != nil {
		h.worker.stop(true)
		h.worker = nil
	}
}
func timeout(name string) time.Duration {
	if name == "sap_export_excel" {
		return 3 * time.Minute
	}
	if name == "sap_set_batch_fields" {
		return 10 * time.Minute
	}
	if name == "sap_read_table" {
		return 120 * time.Second
	}
	return 60 * time.Second
}
func (h *Host) Run(parent context.Context, req sap.Request) sap.Result {
	ctx, cancel := context.WithTimeout(parent, timeout(req.Name))
	defer cancel()
	queued := sap.Failure("QUEUE_TIMEOUT", "请求已取消或等待超时，未提交给 SAP。")
	select {
	case h.gate <- struct{}{}:
		defer func() { <-h.gate }()
	case <-ctx.Done():
		return queued
	}
	if ctx.Err() != nil {
		return queued
	}
	if h.worker == nil {
		w, e := h.start()
		if e != nil {
			return sap.Failure("WORKER_START", "无法启动独立 COM 进程。请检查 Windows 进程策略及程序文件。")
		}
		h.worker = w
	}
	if ctx.Err() != nil {
		return queued
	}
	w := h.worker
	ch := make(chan sap.Result, 1)
	go func() {
		var res sap.Result
		if w.request.Encode(req) != nil || w.answer.Decode(&res) != nil {
			ch <- nil
			return
		}
		ch <- res
	}()
	code := "WORKER_EXIT"
	select {
	case r := <-ch:
		if r != nil {
			return r
		}
	case <-ctx.Done():
		code = "EXECUTION_TIMEOUT"
	}
	w.stop(false)
	h.worker = nil
	r := sap.Failure(code, "工作进程已中止，SAP 可能已收到操作。请核实实际结果后重新绑定，不要直接重试。")
	r["outcome_unknown"] = true
	return r
}
