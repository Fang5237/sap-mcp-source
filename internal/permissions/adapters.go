package permissions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/tidwall/sjson"
)

const permissionPrefix = "mcp__sap-gui-stable__"
const permissionServer = "sap-gui-stable"

var permissionToolName = regexp.MustCompile("^sap_[a-zA-Z0-9_]+$")
var permissionBOM = []byte{0xef, 0xbb, 0xbf}

// Parse returns explicit native rules and warnings about inherited restrictions.
func Parse(client string, data []byte, names []string) (map[string]Mode, map[string]string, error) {
	data = bytes.TrimPrefix(data, permissionBOM)
	if client == "codex" {
		return parseCodexPermissions(data, names)
	}
	if client != "claude" && client != "workbuddy" {
		return nil, nil, fmt.Errorf("不支持的智能体 %q", client)
	}
	doc, lists, err := permissionJSON(data)
	if err != nil {
		return nil, nil, err
	}
	modes, warnings := map[string]Mode{}, map[string]string{}
	for _, name := range names {
		if !permissionToolName.MatchString(name) {
			return nil, nil, fmt.Errorf("工具名称无效 %q", name)
		}
		modes[name] = Default
		count := 0
		order := []Mode{Ask, Allow, Deny}
		if client == "claude" {
			order = []Mode{Allow, Ask, Deny}
		}
		for _, mode := range order {
			for _, rule := range lists[string(mode)] {
				if rule == permissionPrefix+name {
					modes[name] = mode
					count++
				} else if permissionRuleMatches(rule, name) {
					warnings[name] = joinPermissionWarning(warnings[name], "存在通配符、服务级或带参数规则，需核对实际权限")
				}
			}
		}
		if count > 1 {
			warnings[name] = joinPermissionWarning(warnings[name], "同一工具存在多条明确权限规则")
		}
		if p, ok := doc["permissions"].(map[string]any); ok {
			if p["defaultMode"] == "bypassPermissions" {
				warnings[name] = joinPermissionWarning(warnings[name], "配置启用了免确认模式，询问规则可能不会生效")
			}
		}
	}
	return modes, warnings, nil
}

// Edit changes exact SAP rules. The caller provides locking and atomic file publication.
func Edit(client string, data []byte, changes map[string]Mode) ([]byte, error) {
	for name, mode := range changes {
		if !permissionToolName.MatchString(name) {
			return nil, fmt.Errorf("工具名称无效 %q", name)
		}
		if mode != Default && mode != Allow && mode != Ask && mode != Deny {
			return nil, fmt.Errorf("工具 %s 的权限无效", name)
		}
	}
	bom := bytes.HasPrefix(data, permissionBOM)
	old := bytes.TrimPrefix(data, permissionBOM)
	var next []byte
	var err error
	switch client {
	case "codex":
		next, err = editCodexPermissions(old, changes)
	case "workbuddy", "claude":
		next, err = editJSONPermissions(old, changes)
	default:
		return nil, fmt.Errorf("不支持的智能体 %q", client)
	}
	if err != nil {
		return nil, err
	}
	if bytes.Equal(next, old) {
		return bytes.Clone(data), nil
	}
	if bom {
		next = append(bytes.Clone(permissionBOM), next...)
	}
	return next, nil
}

func joinPermissionWarning(old, next string) string {
	if old == "" {
		return next
	}
	if strings.Contains(old, next) {
		return old
	}
	return old + "；" + next
}
func permissionRuleMatches(rule, name string) bool {
	target := permissionPrefix + name
	selector, _, _ := strings.Cut(rule, "(")
	if selector == "mcp__"+permissionServer || selector == target {
		return true
	}
	ok, err := path.Match(selector, target)
	return err == nil && ok
}
func equalPermissionStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
func sortedPermissionChanges(changes map[string]Mode) []string {
	names := make([]string, 0, len(changes))
	for name := range changes {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Reject duplicate keys before running the source-preserving JSON editor.
func permissionJSON(data []byte) (map[string]any, map[string][]string, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	value, err := permissionJSONValue(dec)
	if err != nil {
		return nil, nil, fmt.Errorf("权限 JSON 配置无效：%w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, nil, fmt.Errorf("权限 JSON 配置包含多余内容")
	}
	root, ok := value.(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("权限 JSON 配置必须是对象")
	}
	lists := map[string][]string{}
	if p, exists := root["permissions"]; exists {
		rules, ok := p.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("permissions 必须是对象")
		}
		for _, key := range []string{"allow", "ask", "deny"} {
			v, exists := rules[key]
			if !exists {
				continue
			}
			arr, ok := v.([]any)
			if !ok {
				return nil, nil, fmt.Errorf("permissions.%s 必须是字符串列表", key)
			}
			lists[key] = []string{}
			for _, item := range arr {
				s, ok := item.(string)
				if !ok || strings.TrimSpace(s) == "" {
					return nil, nil, fmt.Errorf("permissions.%s 含有无效规则", key)
				}
				lists[key] = append(lists[key], s)
			}
		}
	}
	return root, lists, nil
}
func permissionJSONValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		obj := map[string]any{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, fmt.Errorf("对象键无效")
			}
			if _, exists := obj[name]; exists {
				return nil, fmt.Errorf("对象键 %q 重复", name)
			}
			v, err := permissionJSONValue(dec)
			if err != nil {
				return nil, err
			}
			obj[name] = v
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim('}') {
			return nil, fmt.Errorf("对象未结束")
		}
		return obj, nil
	case json.Delim('['):
		arr := []any{}
		for dec.More() {
			v, err := permissionJSONValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim(']') {
			return nil, fmt.Errorf("数组未结束")
		}
		return arr, nil
	default:
		return token, nil
	}
}

func editJSONPermissions(data []byte, changes map[string]Mode) ([]byte, error) {
	_, lists, err := permissionJSON(data)
	if err != nil {
		return nil, err
	}
	original := map[string][]string{}
	for key, items := range lists {
		original[key] = append([]string{}, items...)
	}
	for _, name := range sortedPermissionChanges(changes) {
		exactCount := 0
		current := Default
		for key, items := range lists {
			for _, rule := range items {
				if rule == permissionPrefix+name {
					exactCount++
					current = Mode(key)
				}
			}
		}
		if (exactCount == 1 && current == changes[name]) || (exactCount == 0 && changes[name] == Default) {
			continue
		}
		for _, items := range lists {
			for _, rule := range items {
				if changes[name] != Default && rule != permissionPrefix+name && permissionRuleMatches(rule, name) {
					return nil, fmt.Errorf("工具 %s 存在通配符、服务级或带参数规则，请先在客户端处理冲突", name)
				}
			}
		}
		for _, key := range []string{"allow", "ask", "deny"} {
			result := []string{}
			for _, rule := range lists[key] {
				if rule != permissionPrefix+name {
					result = append(result, rule)
				}
			}
			if string(changes[name]) == key {
				result = append(result, permissionPrefix+name)
			}
			if len(result) > 0 || lists[key] != nil {
				lists[key] = result
			}
		}
	}
	next := bytes.Clone(data)
	for _, key := range []string{"allow", "ask", "deny"} {
		if equalPermissionStrings(original[key], lists[key]) {
			continue
		}
		if len(bytes.TrimSpace(next)) == 0 {
			next = []byte("{}\n")
		}
		next, err = sjson.SetBytes(next, "permissions."+key, lists[key])
		if err != nil {
			return nil, err
		}
	}
	if _, _, err := permissionJSON(next); err != nil {
		return nil, err
	}
	return next, nil
}
