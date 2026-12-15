package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"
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
		if strings.ReplaceAll(s[i:j+len(end)], "\r\n", "\n") != block(prev) {
			return nil, conflict
		}
		// A key appended below the marker still belongs to this TOML table.
		var expected struct {
			Servers map[string]map[string]any `toml:"mcp_servers"`
		}
		if toml.Unmarshal([]byte(block(prev)), &expected) != nil || !reflect.DeepEqual(existing, expected.Servers[sap.Name]) {
			return nil, conflict
		}
		if prev == target {
			return old, nil
		}
		if target != "" {
			s = s[:i] + block(target) + s[j+len(end):]
			target = ""
		} else {
			tail := s[j+len(end):]
			if strings.HasPrefix(tail, "\r\n") {
				tail = tail[2:]
			} else {
				tail = strings.TrimPrefix(tail, "\n")
			}
			s = s[:i] + tail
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
func block(target string) string {
	b, _ := json.Marshal(target)
	return fmt.Sprintf("%s\n[mcp_servers.%s]\ncommand = %s\nargs = [\"serve\"]\nstartup_timeout_sec = 20\ntool_timeout_sec = 135\nenabled = true\n%s", begin, sap.Name, b, end)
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
	if len(old) == 0 && target == "" {
		return old, nil
	}
	if len(old) == 0 {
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
			return nil, conflict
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
	entry := map[string]any{"command": target, "args": []string{"serve"}}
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
