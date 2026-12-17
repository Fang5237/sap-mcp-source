package setup

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/pelletier/go-toml/v2"
	"github.com/tidwall/sjson"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sap-gui-stable/internal/sap"
	"strings"
	"unicode/utf8"
)

type upgrade struct {
	online   bool
	initial  bool
	repaired bool
	arch     string
	binary   []byte
	notes    []string
	probe    func(context.Context, string, bool) (string, error)
}

func (u *upgrade) warn(s string) { u.notes = append(u.notes, s) }
func (env Environment) Maintain(action string, names []string, binary []byte) (string, error) {
	if action != "install" && action != "uninstall" {
		return "", invalid
	}
	u := &upgrade{binary: binary, probe: verifyService}
	_, err := env.run(action, names, "", nil, u)
	return strings.Join(u.notes, "\r\n"), err
}

var pythonName = regexp.MustCompile("^(py|pythonw?([23]([.][0-9]+)?)?)([.]exe)?$")
var pyFlag = regexp.MustCompile("^(-[23]([.][0-9]+)?(-32|-64)?|-[BEIOPsSu]+)$")

func oldProgramPath(env Environment, cmd string) bool {
	if env.pathValid(cmd) {
		return true
	}
	// An alias may point at the other installation root. Never clean its files.
	if env.Files[DesktopClient] != "" {
		env.Root = filepath.Dir(env.Root)
	} else {
		env.Root = filepath.Join(env.Root, "desktop")
	}
	return env.pathValid(cmd)
}
func (env Environment) legacy(entry map[string]any) bool {
	cmd, _ := entry["command"].(string)
	base := strings.ToLower(filepath.Base(cmd))
	if oldProgramPath(env, cmd) {
		return true
	}
	args, _ := entry["args"].([]any)
	if base == sap.Name+".exe" && filepath.IsAbs(cmd) && filepath.VolumeName(cmd) != "" && !strings.HasPrefix(cmd, "\\\\") {
		info, err := buildinfo.ReadFile(cmd)
		return err == nil && info.Path == "sap-gui-stable/cmd/sap-gui-stable"
	}
	if !pythonName.MatchString(base) {
		return false
	}
	for len(args) > 0 {
		v, _ := args[0].(string)
		if !pyFlag.MatchString(v) {
			break
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return false
	}
	script, _ := args[0].(string)
	if script == "-m" {
		return len(args) > 1 && (args[1] == "sap_gui_stable" || args[1] == "sap_gui_stable.server")
	}
	return strings.EqualFold(filepath.Base(filepath.Dir(script)), "sap_gui_stable") && (strings.EqualFold(filepath.Base(script), "server.py") || strings.EqualFold(filepath.Base(script), "__main__.py"))
}
func decodeServers(client string, data []byte) (map[string]any, map[string]any, error) {
	root := map[string]any{}
	key := "mcpServers"
	if !utf8.Valid(data) {
		return nil, nil, invalid
	}
	if client == "codex" {
		key = "mcp_servers"
		if toml.Unmarshal(data, &root) != nil {
			return nil, nil, invalid
		}
	} else if data != nil && !(client == "workbuddy" && len(bytes.TrimSpace(data)) == 0) {
		obj, e := object(data)
		if e != nil {
			return nil, nil, e
		}
		if raw, ok := obj[key]; ok {
			items, e := object(raw)
			if e != nil {
				return nil, nil, e
			}
			for _, v := range items {
				if bytes.HasPrefix(bytes.TrimSpace(v), []byte("{")) {
					if _, e = object(v); e != nil {
						return nil, nil, e
					}
				}
			}
		}
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		if d.Decode(&root) != nil {
			return nil, nil, invalid
		}
	}
	servers := map[string]any{}
	if v, ok := root[key]; ok {
		var good bool
		servers, good = v.(map[string]any)
		if !good {
			return nil, nil, invalid
		}
	}
	root[key] = servers
	return root, servers, nil
}
func (env Environment) migrate(client string, b []byte, prev, target string, unused map[string]bool, u *upgrade) ([]byte, error) {
	bom := []byte{239, 187, 191}
	data := bytes.TrimPrefix(b, bom)
	root, servers, e := decodeServers(client, data)
	if e != nil {
		return nil, e
	}
	changed := false
	removed := map[string]bool{}
	perms := map[string]any{}
	for name, v := range servers {
		entry, _ := v.(map[string]any)
		cmd, _ := entry["command"].(string)
		same := strings.EqualFold(name, sap.Name)
		if !same && !env.legacy(entry) {
			if strings.Contains(strings.ToLower(name+cmd), "sap") {
				u.warn(client + " 有无法确认归属的服务，已保留，请检查。")
			}
			continue
		}
		if env.pathValid(cmd) {
			unused[cmd] = true
		}
		if client == "codex" && name == sap.Name {
			for _, k := range []string{"enabled_tools", "disabled_tools", "default_tools_approval_mode", "tools"} {
				if v, ok := entry[k]; ok {
					perms[k] = v
				}
			}
		}
		if name != sap.Name {
			changed = true
		}
		removed[name] = true
		delete(servers, name)
	}
	if !changed {
		if out, err := edit(client, b, prev, target); err == nil {
			return out, nil
		}
	}
	var out []byte
	if client == "codex" {
		if len(servers) == 0 {
			delete(root, "mcp_servers")
		}
		out, e = keepCodexTables(data, root, removed)
		if e != nil {
			return nil, e
		}
		out = append(out, []byte("\n"+block(target)+"\n")...)
		if len(perms) > 0 {
			if _, ok := codexManagedEntry(perms); !ok {
				return nil, invalid
			}
			p, err := toml.Marshal(map[string]any{"mcp_servers": map[string]any{sap.Name: perms}})
			if err != nil {
				return nil, err
			}
			lines := strings.Split(string(p), "\n")
			for _, l := range lines {
				if l == "[mcp_servers]" || l == "[mcp_servers."+sap.Name+"]" {
					continue
				}
				out = append(out, []byte(l+"\n")...)
			}
		}
	} else {
		servers[sap.Name] = configEntry(client, target)
		// Preserve unrelated client keys byte-for-byte, including large numbers.
		oldRoot, err := object(data)
		if err != nil {
			return nil, err
		}
		var entries map[string]json.RawMessage
		if raw, ok := oldRoot["mcpServers"]; ok {
			entries, err = object(raw)
			if err != nil {
				return nil, err
			}
		} else {
			entries = map[string]json.RawMessage{}
		}
		for name := range removed {
			delete(entries, name)
		}
		entries[sap.Name], err = json.Marshal(servers[sap.Name])
		if err != nil {
			return nil, err
		}
		out, e = sjson.SetBytes(data, "mcpServers", entries)
	}
	if e != nil {
		return nil, e
	}
	if bytes.HasPrefix(b, bom) {
		out = append(bom, out...)
	}
	checked, e := edit(client, out, target, target)
	if e != nil || !bytes.Equal(out, checked) {
		return nil, invalid
	}
	return out, nil
}
func (env Environment) disposable(p string) bool {
	if !env.pathValid(p) {
		return false
	}
	for d := p; ; d = filepath.Dir(d) {
		ptr, err := windows.UTF16PtrFromString(d)
		if err != nil {
			return false
		}
		attrs, err := windows.GetFileAttributes(ptr)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if !intact(p) {
		return false
	}
	other, err := Desktop()
	if env.Files[DesktopClient] != "" {
		other, err = User()
	}
	if err != nil {
		return false
	}
	if exists(other.journal()) {
		return false
	}
	for _, group := range []Environment{env, other} {
		for client, file := range group.Files {
			b, err := read(file)
			if err != nil {
				return false
			}
			root, _, err := decodeServers(client, bytes.TrimPrefix(b, []byte{239, 187, 191}))
			if err != nil {
				return false
			}
			raw, err := json.Marshal(root)
			if err != nil || strings.Contains(strings.ToLower(string(raw)), strings.ToLower(filepath.Base(filepath.Dir(p)))) {
				return false
			}
		}
	}
	return true
}
func (env Environment) validate(names []string, target string, u *upgrade) error {
	h, _, err := env.load()
	if err != nil {
		return err
	}
	for _, name := range names {
		if current(h[name]) != target {
			return recordError
		}
		b, err := read(env.Files[name])
		if err != nil {
			return err
		}
		next, err := edit(name, b, target, target)
		if err != nil || !bytes.Equal(next, b) {
			return fmt.Errorf("%s 配置验证失败", name)
		}
	}
	if target == "" {
		return nil
	}
	b, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(b, u.binary) {
		return errors.New("服务校验失败")
	}
	_, err = u.probe(context.Background(), target, false)
	return err
}

// Preserve comments and formatting when registrations occupy normal TOML tables.
// Dotted and inline declarations require re-encoding the remaining document.
func keepCodexTables(data []byte, root map[string]any, removed map[string]bool) ([]byte, error) {
	s := string(data)
	if removed[sap.Name] && strings.Count(s, begin) == 1 && strings.Count(s, end) == 1 {
		s = strings.Replace(s, begin, "", 1)
		s = strings.Replace(s, end, "", 1)
	}
	b := []byte(removeNamedTables(s, removed))
	doc := map[string]any{}
	if toml.Unmarshal(b, &doc) == nil && reflect.DeepEqual(doc, root) {
		return b, nil
	}
	b, err := toml.Marshal(root)
	if err != nil {
		return nil, err
	}
	doc = map[string]any{}
	if toml.Unmarshal(b, &doc) != nil || !reflect.DeepEqual(doc, root) {
		return nil, invalid
	}
	return b, nil
}
