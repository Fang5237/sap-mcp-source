package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
	"github.com/tidwall/sjson"
	"sap-gui-stable/internal/sap"
)

const begin = "# BEGIN sap-gui-stable (managed)"
const end = "# END sap-gui-stable (managed)"
const key = "mcpServers." + sap.Name

var conflict = errors.New("发现同名的非托管配置或手工改动，已保留原配置，请检查后再试")
var invalid = errors.New("配置文件格式异常，未覆盖")

func editCodex(old []byte, prev, target string) ([]byte, error) {
	var doc struct {
		Servers map[string]map[string]any `toml:"mcp_servers"`
	}
	if toml.Unmarshal(old, &doc) != nil {
		return nil, invalid
	}
	s := string(old)
	existing, found := doc.Servers[sap.Name]
	if found {
		i, j := strings.Index(s, begin), strings.Index(s, end)
		if prev == "" || existing["command"] != prev || i < 0 || j < i || strings.Count(s, begin) != 1 || strings.Count(s, end) != 1 {
			return nil, conflict
		}
		actualBlock := strings.ReplaceAll(s[i:j+len(end)], "\r\n", "\n")
		if actualBlock != block(prev) && actualBlock != strings.Replace(block(prev), `"serve", "codex"`, `"serve"`, 1) {
			return nil, conflict
		}
		// A key appended below the marker still belongs to this TOML table.
		var expected struct {
			Servers map[string]map[string]any `toml:"mcp_servers"`
		}
		managed, valid := codexManagedEntry(existing)
		if toml.Unmarshal([]byte(actualBlock), &expected) != nil || !valid || !reflect.DeepEqual(managed, expected.Servers[sap.Name]) {
			return nil, conflict
		}
		if prev == target {
			return old, nil
		}
		if target != "" {
			s = s[:i] + block(target) + s[j+len(end):]
			target = ""
		} else {
			s = removeCodexServer(s, i)
		}
	} else if strings.Contains(s, begin) || strings.Contains(s, end) {
		return nil, conflict
	}
	if target != "" {
		if len(s) > 0 && !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += block(target) + "\n"
	}
	var parsed map[string]any
	if toml.Unmarshal([]byte(s), &parsed) != nil {
		return nil, invalid
	}
	return []byte(s), nil
}

// Native permissions belong to the client. The executable update changes only
// the canonical managed block and keeps these settings verbatim.
func codexManagedEntry(entry map[string]any) (map[string]any, bool) {
	managed := make(map[string]any)
	approval := func(v any) bool {
		switch v {
		case "auto", "prompt", "writes", "approve":
			return true
		}
		return false
	}
	for name, value := range entry {
		switch name {
		case "enabled_tools", "disabled_tools":
			items, ok := value.([]any)
			if !ok {
				return nil, false
			}
			for _, item := range items {
				if s, ok := item.(string); !ok || strings.TrimSpace(s) == "" {
					return nil, false
				}
			}
		case "default_tools_approval_mode":
			if !approval(value) {
				return nil, false
			}
		case "tools":
			entries, ok := value.(map[string]any)
			if !ok {
				return nil, false
			}
			for _, item := range entries {
				tool, ok := item.(map[string]any)
				if !ok {
					return nil, false
				}
				for k, v := range tool {
					if k == "output_token_limit" {
						if limit, ok := v.(int64); ok && limit >= 0 {
							continue
						}
					} else if k == "approval_mode" && approval(v) {
						continue
					}
					return nil, false
				}
			}
		default:
			managed[name] = value
		}
	}
	return managed, true
}

// Uninstall removes this server's permission subtables with its transport.
// Parsed table names handle quoted keys and multiline values without matching
// strings inside values or rewriting unrelated TOML tables.
func removeCodexServer(s string, marker int) string {
	// Remove the marker before measuring table offsets. A user-owned permission
	// subtable can precede the managed block, including immediately above it.
	markerEnd := marker + len(begin)
	if strings.HasPrefix(s[markerEnd:], "\r\n") {
		markerEnd += 2
	} else if strings.HasPrefix(s[markerEnd:], "\n") {
		markerEnd++
	}
	s = s[:marker] + s[markerEnd:]
	return removeNamedTables(s, map[string]bool{sap.Name: true})
}
func removeNamedTables(s string, names map[string]bool) string {
	type span struct{ start, end int }
	var ranges []span
	var parser unstable.Parser
	parser.Reset([]byte(s))
	start, own := 0, false
	for parser.NextExpression() {
		n := parser.Expression()
		if n.Kind != unstable.Table && n.Kind != unstable.ArrayTable {
			continue
		}
		var keys []string
		key := n.Key()
		position := 0
		for key.Next() {
			if len(keys) == 0 {
				position = int(key.Node().Raw.Offset)
			}
			keys = append(keys, string(key.Node().Data))
		}
		next := strings.LastIndex(s[:position], "\n") + 1
		if own {
			ranges = append(ranges, span{start, next})
		}
		start, own = next, len(keys) >= 2 && keys[0] == "mcp_servers" && names[keys[1]]
	}
	if own {
		ranges = append(ranges, span{start, len(s)})
	}
	for i := len(ranges) - 1; i >= 0; i-- {
		r := ranges[i]
		// Keep standalone comments introducing the next section or ending the file.
		for r.end > r.start {
			line := strings.LastIndex(strings.TrimSuffix(s[:r.end], "\n"), "\n") + 1
			value := strings.TrimSpace(s[line:r.end])
			if value == end || (value != "" && !strings.HasPrefix(value, "#")) {
				break
			}
			r.end = line
		}
		s = s[:r.start] + s[r.end:]
	}
	return s
}

func block(target string) string {
	b, _ := json.Marshal(target)
	return fmt.Sprintf("%s\n[mcp_servers.%s]\ncommand = %s\nargs = [\"serve\", \"codex\"]\nstartup_timeout_sec = 20\ntool_timeout_sec = 135\nenabled = true\n%s", begin, sap.Name, b, end)
}

// Decode keys before comparing them. Map unmarshalling alone accepts duplicate
// keys and can select a different entry from the in-place JSON editor.
func object(data []byte) (map[string]json.RawMessage, error) {
	if !json.Valid(data) {
		return nil, invalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, invalid
	}
	result := make(map[string]json.RawMessage)
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		if err != nil || !ok {
			return nil, invalid
		}
		if _, found := result[name]; found {
			return nil, conflict
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, invalid
		}
		result[name] = value
	}
	return result, nil
}

func editJSON(client string, old []byte, prev, target string) ([]byte, error) {
	blank := len(old) == 0 || client == "workbuddy" && len(bytes.TrimSpace(old)) == 0
	if blank && target == "" {
		return old, nil
	}
	if blank {
		old = []byte("{}\n")
	}
	root, err := object(old)
	if err != nil {
		return nil, err
	}
	var entries map[string]json.RawMessage
	if v, ok := root["mcpServers"]; ok {
		entries, err = object(v)
		if err != nil {
			return nil, err
		}
	}
	if current, ok := entries[sap.Name]; ok {
		if _, err := object(current); err != nil {
			return nil, conflict
		}
		var entry map[string]any
		if json.Unmarshal(current, &entry) != nil || prev == "" || entry["command"] != prev {
			return nil, conflict
		}
		expected := configEntry(client, prev)
		x, _ := json.Marshal(entry)
		y, _ := json.Marshal(expected)
		if !bytes.Equal(x, y) {
			expected["args"] = []string{"serve"}
			y, _ = json.Marshal(expected)
			if !bytes.Equal(x, y) {
				return nil, conflict
			}
		}
		if prev == target {
			return old, nil
		}
	}
	var out []byte
	var e error
	if target == "" {
		out, e = sjson.DeleteBytes(old, key)
	} else {
		out, e = sjson.SetBytes(old, key, configEntry(client, target))
	}
	if e != nil || !json.Valid(out) {
		return nil, invalid
	}
	return out, nil
}
func configEntry(client, target string) map[string]any {
	entry := map[string]any{"command": target, "args": []string{"serve", client}}
	if client == "claude" {
		entry["type"] = "stdio"
	}
	return entry
}
func edit(client string, old []byte, prev, target string) ([]byte, error) {
	prefix := []byte{0xef, 0xbb, 0xbf}
	bom := bytes.HasPrefix(old, prefix)
	if bom {
		old = old[3:]
	}
	var next []byte
	var e error
	if client == "codex" {
		next, e = editCodex(old, prev, target)
	} else {
		next, e = editJSON(client, old, prev, target)
	}
	if bom {
		next = append(prefix, next...)
	}
	return next, e
}
