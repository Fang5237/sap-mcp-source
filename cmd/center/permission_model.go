package main

import (
	"fmt"
	"sort"
	"strings"

	"sap-gui-stable/internal/permissions"
)

var permissionModes = []permissions.Mode{permissions.Default, permissions.Allow, permissions.Ask, permissions.Deny}
var permissionModeLabels = []string{"跟随默认", "允许", "询问", "拒绝"}
var permissionClients = []string{"workbuddy", "codex", "claude"}
var permissionClientLabels = []string{"WorkBuddy", "Codex", "Claude Code"}

type permissionDraft struct {
	snapshot *permissions.Snapshot
	changes  map[string]permissions.Mode
}

func newPermissionDraft(snapshot *permissions.Snapshot) *permissionDraft {
	return &permissionDraft{snapshot: snapshot, changes: make(map[string]permissions.Mode)}
}

func (d *permissionDraft) original(name string) permissions.Mode {
	if mode := d.snapshot.Modes[name]; mode != "" {
		return mode
	}
	return permissions.Default
}

func (d *permissionDraft) mode(name string) permissions.Mode {
	if mode, exists := d.changes[name]; exists {
		return mode
	}
	return d.original(name)
}

func (d *permissionDraft) set(name string, mode permissions.Mode) {
	if d.original(name) == mode {
		delete(d.changes, name)
	} else {
		d.changes[name] = mode
	}
}

func permissionModeLabel(mode permissions.Mode) string {
	for i, value := range permissionModes {
		if mode == value {
			return permissionModeLabels[i]
		}
	}
	return "未知规则"
}

func permissionMatches(tool permissions.Tool, d *permissionDraft, search, group string, mode permissions.Mode, changed bool) bool {
	text := strings.ToLower(tool.Name + " " + tool.Label + " " + tool.Description)
	_, dirty := d.changes[tool.Name]
	return (search == "" || strings.Contains(text, strings.ToLower(strings.TrimSpace(search)))) &&
		(group == "" || tool.Group == group) && (mode == "" || mode == d.mode(tool.Name)) && (!changed || dirty)
}

func permissionPreview(d *permissionDraft, changes map[string]permissions.Mode, catalog []permissions.Tool) string {
	labels := map[string]string{}
	for _, tool := range catalog {
		labels[tool.Name] = tool.Label
	}
	names := make([]string, 0, len(changes))
	for name := range changes {
		names = append(names, name)
	}
	sort.Strings(names)
	var text strings.Builder
	fmt.Fprintf(&text, "%s\r\n%s\r\n\r\n", permissionClientLabel(d.snapshot.Client), d.snapshot.Path)
	for _, name := range names {
		fmt.Fprintf(&text, "%s  %s → %s\r\n%s\r\n", labels[name], permissionModeLabel(d.original(name)), permissionModeLabel(changes[name]), name)
		if warning := d.snapshot.Warnings[name]; warning != "" {
			fmt.Fprintf(&text, "提示  %s\r\n", warning)
		}
		fmt.Fprintln(&text)
	}
	if warning := d.snapshot.Warnings["*"]; warning != "" {
		fmt.Fprintf(&text, "其他规则提示\r\n%s\r\n", warning)
	}
	return text.String()
}

func permissionClientLabel(client string) string {
	for i, name := range permissionClients {
		if client == name {
			return permissionClientLabels[i]
		}
	}
	return client
}
