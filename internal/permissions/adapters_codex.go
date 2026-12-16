package permissions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

func permissionMap(v any, label string) (map[string]any, error) {
	if v == nil {
		return map[string]any{}, nil
	}
	out, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s 必须是配置表", label)
	}
	return out, nil
}

func codexPermissionDoc(data []byte) (map[string]any, bool, error) {
	var root map[string]any
	if toml.Unmarshal(data, &root) != nil {
		return nil, false, fmt.Errorf("Codex TOML 配置无效，未修改文件")
	}
	servers, err := permissionMap(root["mcp_servers"], "mcp_servers")
	if err != nil {
		return nil, false, err
	}
	value, exists := servers[permissionServer]
	server, err := permissionMap(value, "mcp_servers.sap-gui-stable")
	if err != nil {
		return nil, false, err
	}
	for _, key := range []string{"enabled_tools", "disabled_tools"} {
		if _, _, err := permissionStringList(server, key); err != nil {
			return nil, false, err
		}
	}
	if value, exists := server["enabled"]; exists {
		if _, ok := value.(bool); !ok {
			return nil, false, fmt.Errorf("Codex enabled 必须为布尔值")
		}
	}
	if value, exists := server["default_tools_approval_mode"]; exists {
		if !validCodexApproval(value) {
			return nil, false, fmt.Errorf("Codex 默认工具审批模式无效")
		}
	}
	tools, err := permissionMap(server["tools"], "tools")
	if err != nil {
		return nil, false, err
	}
	for _, value := range tools {
		tool, err := permissionMap(value, "tool")
		if err != nil {
			return nil, false, err
		}
		if value, exists := tool["approval_mode"]; exists && !validCodexApproval(value) {
			return nil, false, fmt.Errorf("Codex 工具审批模式无效")
		}
	}
	return server, exists, nil
}

func validCodexApproval(v any) bool {
	return v == "auto" || v == "prompt" || v == "writes" || v == "approve"
}
func permissionStringList(doc map[string]any, key string) ([]string, bool, error) {
	value, exists := doc[key]
	if !exists {
		return nil, false, nil
	}
	arr, ok := value.([]any)
	if !ok {
		return nil, true, fmt.Errorf("%s 必须为字符串列表", key)
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, true, fmt.Errorf("%s 包含无效的工具名称", key)
		}
		out = append(out, s)
	}
	return out, true, nil
}
func containsPermissionString(items []string, name string) bool {
	for _, value := range items {
		if value == name {
			return true
		}
	}
	return false
}

func parseCodexPermissions(data []byte, names []string) (map[string]Mode, map[string]string, error) {
	server, exists, err := codexPermissionDoc(data)
	if err != nil {
		return nil, nil, err
	}
	disabled, _, _ := permissionStringList(server, "disabled_tools")
	enabled, whitelist, _ := permissionStringList(server, "enabled_tools")
	tools, _ := permissionMap(server["tools"], "tools")
	modes, warnings := map[string]Mode{}, map[string]string{}
	for _, name := range names {
		if !permissionToolName.MatchString(name) {
			return nil, nil, fmt.Errorf("工具名称无效 %q", name)
		}
		modes[name] = Default
		if !exists {
			warnings[name] = "尚未注册 SAP MCP 服务"
		}
		tool, _ := permissionMap(tools[name], "tool")
		if mode, ok := tool["approval_mode"].(string); ok {
			switch mode {
			case "approve":
				modes[name] = Allow
			case "prompt":
				modes[name] = Ask
			default:
				warnings[name] = "原生审批模式为 " + mode + "，界面显示跟随默认，保存其他工具时保留原值"
			}
		}
		if value, ok := server["default_tools_approval_mode"].(string); ok {
			warnings[name] = joinPermissionWarning(warnings[name], "服务默认审批策略为 "+value)
		}
		if whitelist && !containsPermissionString(enabled, name) {
			modes[name] = Deny
			warnings[name] = joinPermissionWarning(warnings[name], "工具不在已有 enabled_tools 白名单中")
		}
		if containsPermissionString(disabled, name) {
			if modes[name] == Ask || modes[name] == Allow {
				warnings[name] = joinPermissionWarning(warnings[name], "审批规则被 disabled_tools 禁用覆盖")
			}
			modes[name] = Deny
		}
		if server["enabled"] == false {
			warnings[name] = joinPermissionWarning(warnings[name], "SAP MCP 服务已在客户端禁用")
		}
	}
	return modes, warnings, nil
}

func editCodexPermissions(data []byte, changes map[string]Mode) ([]byte, error) {
	server, exists, err := codexPermissionDoc(data)
	if err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return bytes.Clone(data), nil
	}
	if !exists {
		return nil, fmt.Errorf("请先安装或注册 Codex 的 SAP MCP 服务")
	}
	disabled, hadDisabled, _ := permissionStringList(server, "disabled_tools")
	enabled, whitelist, _ := permissionStringList(server, "enabled_tools")
	values := map[string]*string{}
	for _, name := range sortedPermissionChanges(changes) {
		mode := changes[name]
		if mode == Allow || mode == Ask {
			if whitelist && !containsPermissionString(enabled, name) {
				return nil, fmt.Errorf("工具 %s 不在已有 enabled_tools 白名单中，请先在客户端处理白名单限制", name)
			}
			if server["enabled"] == false {
				return nil, fmt.Errorf("SAP MCP 服务已禁用，请先在客户端启用")
			}
		}
		next := []string{}
		found := false
		for _, tool := range disabled {
			if tool == name {
				if mode == Deny && !found {
					next = append(next, tool)
					found = true
				}
			} else {
				next = append(next, tool)
			}
		}
		if mode == Deny && !found {
			next = append(next, name)
		}
		disabled = next
		var setting *string
		if mode == Allow || mode == Ask {
			value := "\"approve\""
			if mode == Ask {
				value = "\"prompt\""
			}
			setting = &value
		}
		values[permissionPath([]string{"mcp_servers", permissionServer, "tools", name, "approval_mode"})] = setting
	}
	original, _, _ := permissionStringList(server, "disabled_tools")
	if !equalPermissionStrings(disabled, original) {
		raw, _ := json.Marshal(disabled)
		value := string(raw)
		if len(disabled) == 0 && !hadDisabled {
			values[permissionPath([]string{"mcp_servers", permissionServer, "disabled_tools"})] = nil
		} else {
			values[permissionPath([]string{"mcp_servers", permissionServer, "disabled_tools"})] = &value
		}
	}
	return changePermissionTOML(data, values)
}

type permissionTOMLSpan struct{ start, valueStart, valueEnd int }
type permissionTOMLPatch struct {
	start, end int
	text       string
}

func permissionPath(parts []string) string { return strings.Join(parts, "\x00") }
func permissionNodeKeys(n *unstable.Node) []string {
	keys := []string{}
	it := n.Key()
	for it.Next() {
		keys = append(keys, string(it.Node().Data))
	}
	return keys
}

// TOML arrays have no AST raw range. Scan only already validated source and
// retain comments, string quoting, and unrelated tables byte-for-byte.
func permissionValueEnd(data []byte, start int) (int, error) {
	depth := 0
	quote := byte(0)
	triple := false
	for i := start; i < len(data); i++ {
		c := data[i]
		if quote != 0 {
			if quote == '"' && c == '\\' {
				i++
				continue
			}
			if c == quote {
				if triple {
					if i+2 < len(data) && data[i+1] == quote && data[i+2] == quote {
						i += 2
						quote = 0
					}
				} else {
					quote = 0
				}
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			triple = i+2 < len(data) && data[i+1] == c && data[i+2] == c
			if triple {
				i += 2
			}
			continue
		}
		if c == '#' {
			if depth == 0 {
				return permissionTrimEnd(data, start, i), nil
			}
			for i < len(data) && data[i] != '\n' {
				i++
			}
			continue
		}
		if c == '[' || c == '{' {
			depth++
			continue
		}
		if c == ']' || c == '}' {
			if depth == 0 {
				return permissionTrimEnd(data, start, i), nil
			}
			depth--
			continue
		}
		if depth == 0 && (c == '\n' || c == '\r' || c == ',') {
			return permissionTrimEnd(data, start, i), nil
		}
	}
	if quote != 0 || depth != 0 {
		return 0, fmt.Errorf("无法定位 TOML 权限值")
	}
	return permissionTrimEnd(data, start, len(data)), nil
}
func permissionTrimEnd(data []byte, start, end int) int {
	for end > start && (data[end-1] == ' ' || data[end-1] == '\t') {
		end--
	}
	return end
}

func changePermissionTOML(data []byte, values map[string]*string) ([]byte, error) {
	source := string(data)
	spans := map[string]permissionTOMLSpan{}
	tables := map[string]int{}
	current := []string{}
	currentKey := ""
	var p unstable.Parser
	p.Reset(data)
	for p.NextExpression() {
		n := p.Expression()
		switch n.Kind {
		case unstable.Table, unstable.ArrayTable:
			keys := permissionNodeKeys(n)
			it := n.Key()
			it.Next()
			position := int(it.Node().Raw.Offset)
			lineStart := strings.LastIndex(source[:position], "\n") + 1
			tables[currentKey] = lineStart
			current = keys
			currentKey = permissionPath(keys)
		case unstable.KeyValue:
			keys := permissionNodeKeys(n)
			it := n.Key()
			first, last := -1, 0
			for it.Next() {
				node := it.Node()
				if first < 0 {
					first = int(node.Raw.Offset)
				}
				last = int(node.Raw.Offset + node.Raw.Length)
			}
			eq := strings.IndexByte(source[last:], '=')
			if eq < 0 {
				return nil, fmt.Errorf("无法定位 TOML 权限键")
			}
			valueStart := last + eq + 1
			for valueStart < len(data) && (data[valueStart] == ' ' || data[valueStart] == '\t') {
				valueStart++
			}
			valueEnd, err := permissionValueEnd(data, valueStart)
			if err != nil {
				return nil, err
			}
			full := append(append([]string{}, current...), keys...)
			spans[permissionPath(full)] = permissionTOMLSpan{first, valueStart, valueEnd}
		}
	}
	if p.Error() != nil {
		return nil, fmt.Errorf("无法解析 TOML 权限配置")
	}
	tables[currentKey] = len(data)
	patches := []permissionTOMLPatch{}
	additions := map[string][]string{}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	begin, end := strings.Index(source, "# BEGIN sap-gui-stable (managed)"), strings.Index(source, "# END sap-gui-stable (managed)")
	if end >= 0 {
		end += len("# END sap-gui-stable (managed)")
	}
	for _, key := range keys {
		value := values[key]
		if span, ok := spans[key]; ok {
			if value != nil && strings.HasSuffix(key, "\x00disabled_tools") {
				var wanted []string
				if json.Unmarshal([]byte(*value), &wanted) != nil {
					return nil, fmt.Errorf("禁用工具列表无效")
				}
				preserved, err := preservePermissionArray(source[span.valueStart:span.valueEnd], wanted)
				if err != nil {
					return nil, err
				}
				value = &preserved
			}
			if value != nil && source[span.valueStart:span.valueEnd] == *value {
				continue
			}
			if begin >= 0 && end > begin && span.start >= begin && span.start < end {
				return nil, fmt.Errorf("权限键位于安装程序托管连接区，无法安全修改，请先修复客户端配置")
			}
			if value == nil {
				patches = append(patches, permissionTOMLPatch{span.start, span.valueEnd, ""})
			} else {
				patches = append(patches, permissionTOMLPatch{span.valueStart, span.valueEnd, *value})
			}
		} else if value != nil {
			parts := strings.Split(key, "\x00")
			parentLength := len(parts) - 1
			for parentLength > 0 {
				if _, ok := tables[permissionPath(parts[:parentLength])]; ok {
					break
				}
				parentLength--
			}
			parent := permissionPath(parts[:parentLength])
			quoted := []string{}
			for _, part := range parts[parentLength:] {
				encoded, _ := json.Marshal(part)
				quoted = append(quoted, string(encoded))
			}
			additions[parent] = append(additions[parent], strings.Join(quoted, ".")+" = "+*value)
		}
	}
	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	appendText := ""
	byPosition := map[int]string{}
	parents := make([]string, 0, len(additions))
	for parent := range additions {
		parents = append(parents, parent)
	}
	sort.Strings(parents)
	for _, parent := range parents {
		lines := strings.Join(additions[parent], newline) + newline
		if pos, ok := tables[parent]; ok {
			if pos > 0 && data[pos-1] != '\n' {
				lines = newline + lines
			}
			byPosition[pos] += lines
		} else {
			parts := strings.Split(parent, "\x00")
			quoted := make([]string, len(parts))
			for i, part := range parts {
				raw, _ := json.Marshal(part)
				quoted[i] = string(raw)
			}
			appendText += newline + "[" + strings.Join(quoted, ".") + "]" + newline + lines
		}
	}
	for position, text := range byPosition {
		patches = append(patches, permissionTOMLPatch{position, position, text})
	}
	sort.SliceStable(patches, func(i, j int) bool {
		if patches[i].start == patches[j].start {
			return patches[i].end > patches[j].end
		}
		return patches[i].start > patches[j].start
	})
	next := bytes.Clone(data)
	for _, patch := range patches {
		next = append(append(append([]byte{}, next[:patch.start]...), []byte(patch.text)...), next[patch.end:]...)
	}
	next = append(next, appendText...)
	if _, _, err := codexPermissionDoc(next); err != nil {
		return nil, fmt.Errorf("当前 TOML 配置结构无法安全局部编辑，请在客户端整理为独立权限表后重试")
	}
	return next, nil
}
