package main

import (
	"strings"
	"testing"

	"sap-gui-stable/internal/permissions"
)

func TestPermissionDraftChanges(t *testing.T) {
	d := newPermissionDraft(&permissions.Snapshot{Client: "workbuddy", Modes: map[string]permissions.Mode{"sap_health_check": permissions.Ask}})
	if d.mode("sap_send_key") != permissions.Default {
		t.Fatal("missing rule must inherit")
	}
	d.set("sap_health_check", permissions.Allow)
	if d.mode("sap_health_check") != permissions.Allow || d.snapshot.Modes["sap_health_check"] != permissions.Ask {
		t.Fatal("draft changed source snapshot")
	}
	d.set("sap_health_check", permissions.Ask)
	if len(d.changes) != 0 {
		t.Fatal("returning to initial mode must clear change")
	}
	d.set("sap_send_key", permissions.Default)
	if len(d.changes) != 0 {
		t.Fatal("inherited mode must not create a write")
	}
	d.set("sap_health_check", permissions.Default)
	if len(d.changes) != 1 {
		t.Fatal("removing explicit rule must be represented")
	}
}

func TestPermissionFilters(t *testing.T) {
	tool := permissions.Tool{Name: "sap_health_check", Label: "检查状态", Group: "基础查询", Description: "读取当前连接信息"}
	d := newPermissionDraft(&permissions.Snapshot{Modes: map[string]permissions.Mode{tool.Name: permissions.Ask}})
	for _, search := range []string{"检查", "当前连接", "SAP_HEALTH", ""} {
		if !permissionMatches(tool, d, search, "基础查询", permissions.Ask, false) {
			t.Fatal(search)
		}
	}
	if permissionMatches(tool, d, "", "数据读取", "", false) || permissionMatches(tool, d, "", "", permissions.Deny, false) || permissionMatches(tool, d, "", "", "", true) {
		t.Fatal("filter mismatch accepted")
	}
	d.set(tool.Name, permissions.Deny)
	if !permissionMatches(tool, d, "", "", permissions.Deny, true) {
		t.Fatal("changed filter missed draft")
	}
}

func TestPermissionPreview(t *testing.T) {
	d := newPermissionDraft(&permissions.Snapshot{Client: "codex", Path: "example/config.toml", Modes: map[string]permissions.Mode{"sap_health_check": permissions.Allow}, Warnings: map[string]string{"sap_health_check": "已有通配规则"}})
	text := permissionPreview(d, map[string]permissions.Mode{"sap_health_check": permissions.Deny}, []permissions.Tool{{Name: "sap_health_check", Label: "检查状态"}})
	for _, value := range []string{"Codex", "example/config.toml", "允许 → 拒绝", "sap_health_check", "已有通配规则"} {
		if !strings.Contains(text, value) {
			t.Fatal(value, text)
		}
	}
}
