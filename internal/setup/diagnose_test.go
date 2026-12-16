package setup

import (
	"context"
	"os"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"slices"
	"strings"
	"testing"
)

func TestCheckClients(t *testing.T) {
	env := sandbox(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctx := context.Background()
	calls := 0
	probe := func(_ context.Context, path string, live bool) (string, error) {
		calls++
		if live || !intact(path) {
			t.Fatal("unexpected probe", path, live)
		}
		return "握手成功", nil
	}
	check := func(wantCalls int, required ...string) string {
		t.Helper()
		calls = 0
		result := env.checkClients(ctx, Clients, false, probe)
		if calls != wantCalls {
			t.Fatalf("%d probes: %s", calls, result)
		}
		for _, s := range required {
			if !strings.Contains(result, s) {
				t.Fatalf("missing %q in %s", s, result)
			}
		}
		return result
	}
	check(0, "Codex 未检查", "WorkBuddy 未检查", "Claude Code 未检查", "尚未安装")
	source := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(source, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Apply("install", Clients, source); err != nil {
		t.Fatal(err)
	}
	h, _, err := env.load()
	if err != nil {
		t.Fatal(err)
	}
	path := current(h["workbuddy"])
	check(1, "Codex、WorkBuddy、Claude Code 配置和程序完整。握手成功", "无法确认客户端已连接", sap.Name, path)
	if preview := env.SupportPreview().Text(); strings.Contains(preview, env.Root) || strings.Contains(preview, "握手成功") {
		t.Fatal("local details in support preview")
	}
	failed := env.checkClients(ctx, []string{"workbuddy"}, true, func(_ context.Context, p string, live bool) (string, error) {
		if !live || p != path {
			t.Fatal("incorrect probe")
		}
		return "", os.ErrInvalid
	})
	if !strings.Contains(failed, "检查未完成") || strings.Contains(failed, path) {
		t.Fatal(failed)
	}
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	result := env.checkClients(cancelled, Clients, false, func(context.Context, string, bool) (string, error) { cancel(); return "握手成功", nil })
	if result != "检测已取消。" || env.checkClients(cancelled, Clients, false, probe) != result || calls != 1 {
		t.Fatal(result, calls)
	}
	data, err := os.ReadFile(env.Files["workbuddy"])
	if err != nil {
		t.Fatal(err)
	}
	if err := write(env.Files["workbuddy"], []byte(strings.Replace(string(data), "serve", "wrong", 1))); err != nil {
		t.Fatal(err)
	}
	mixed := check(1, "WorkBuddy 未检查：配置或程序异常", "Codex、Claude Code 配置和程序完整。握手成功")
	if strings.Contains(mixed, path) {
		t.Fatal("unexpected trust path")
	}
	if err := os.Remove(env.Files["codex"]); err != nil {
		t.Fatal(err)
	}
	check(1, "Codex 未检查：配置或程序异常", "Claude Code 配置和程序完整。握手成功")
	if err := write(path, []byte("changed")); err != nil {
		t.Fatal(err)
	}
	check(0, "Claude Code 未检查：配置或程序异常")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(0, "Claude Code 未检查：配置或程序异常")
	if err := write(filepath.Join(env.Root, "state.json"), []byte("invalid")); err != nil {
		t.Fatal(err)
	}
	check(0, "安装记录异常")
}

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	if sap.ReadOnly() || len(sap.VisibleTools()) != 45 {
		t.Fatal("default mode")
	}
	if e := SetReadOnly(true); e != nil || !sap.ReadOnly() {
		t.Fatal(e)
	}
	blocked := strings.Fields("sap_check_query_fields sap_connect sap_execute_transaction sap_send_key sap_set_field sap_set_batch_fields sap_press_button sap_select_checkbox sap_run_query_template sap_set_multi_selection sap_select_dropdown sap_select_radio sap_select_tab sap_handle_dialog sap_select_table_rows sap_open_table_cell sap_filter_table sap_sort_table sap_select_layout sap_navigate_tree sap_select_menu")
	for _, v := range sap.VisibleTools() {
		if slices.Contains(blocked, v.Name) {
			t.Fatal(v.Name)
		}
	}
	if len(sap.VisibleTools()) != len(sap.Tools())-len(blocked) {
		t.Fatal(len(sap.VisibleTools()))
	}
	if e := SetReadOnly(false); e != nil || sap.ReadOnly() {
		t.Fatal(e)
	}
	if sap.LocalDirectory("//server/share") || sap.LocalDirectory("relative") || !sap.LocalDirectory(filepath.Join(dir, "new", "nested")) {
		t.Fatal("local directory policy")
	}
	if SetExportDir("relative") == nil || SetExportDir(dir) != nil || sap.ExportDir() != dir {
		t.Fatal("directory")
	}
	if !strings.Contains(SystemSummary(), "GB") {
		t.Fatal("disk")
	}
	if e := os.Mkdir(filepath.Join(sap.Home(), "readonly"), 0700); e != nil || !sap.ReadOnly() {
		t.Fatal("invalid mode marker")
	}
}
