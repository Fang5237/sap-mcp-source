package permissions

import (
	"bytes"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestPermissionJSONRoundTrip(t *testing.T) {
	for _, client := range []string{"workbuddy", "claude"} {
		for _, mode := range []Mode{Default, Allow, Ask, Deny} {
			original := []byte("\xef\xbb\xbf{\r\n  \"other\" : {\"token\" : \"unchanged\"},\r\n  \"permissions\":{\"allow\":[\"mcp__peer__tool\",\"mcp__sap-gui-stable__sap_read_field\"],\"ask\":[\"mcp__sap-gui-stable__sap_read_field\"],\"deny\":[\"mcp__sap-gui-stable__sap_read_field\"]}\r\n}\r\n")
			next, err := Edit(client, original, map[string]Mode{"sap_read_field": mode})
			if err != nil {
				t.Fatal(client, mode, err)
			}
			if !bytes.HasPrefix(next, permissionBOM) || !bytes.Contains(next, []byte("\"other\" : {\"token\" : \"unchanged\"}")) || !bytes.HasSuffix(next, []byte("\r\n")) {
				t.Fatal("format changed", string(next))
			}
			modes, warnings, err := Parse(client, next, []string{"sap_read_field", "sap_health_check"})
			if err != nil || modes["sap_read_field"] != mode || modes["sap_health_check"] != Default || len(warnings) != 0 {
				t.Fatal(client, mode, modes, warnings, err)
			}
			if !bytes.Contains(next, []byte("mcp__peer__tool")) {
				t.Fatal("peer removed")
			}
		}
	}
}

func TestPermissionJSONRejectsAmbiguity(t *testing.T) {
	for _, raw := range []string{
		"null", "[]", "{}{}", "{\"permissions\":null}",
		"{\"permissions\":{\"allow\":true}}", "{\"permissions\":{\"allow\":[null]}}",
		"{\"permissions\":{},\"permissions\":{}}", "{\"x\":{\"a\":1,\"a\":2}}",
	} {
		if next, err := Edit("workbuddy", []byte(raw), map[string]Mode{"sap_read_field": Allow}); err == nil || next != nil {
			t.Fatal("accepted", raw, err)
		}
	}
	for _, rule := range []string{"mcp__sap-gui-stable__*", "mcp__sap-gui-stable", "mcp__*", "mcp__sap-gui-stable__sap_read_field(*)"} {
		raw := []byte("{\"permissions\":{\"allow\":[\"" + rule + "\"]}}")
		_, warnings, err := Parse("workbuddy", raw, []string{"sap_read_field"})
		if err != nil || warnings["sap_read_field"] == "" {
			t.Fatal("missing warning", rule, err)
		}
		if next, err := Edit("workbuddy", raw, map[string]Mode{"sap_read_field": Ask}); err == nil || next != nil {
			t.Fatal("accepted broad conflict", rule)
		}
	}
}

const permissionManaged = "# BEGIN sap-gui-stable (managed)\n[mcp_servers.sap-gui-stable]\ncommand = 'existing.exe'\nargs = ['serve']\nenabled = true\n# END sap-gui-stable (managed)\n"

func TestPermissionCodexRoundTrip(t *testing.T) {
	for _, mode := range []Mode{Default, Allow, Ask, Deny} {
		original := []byte(permissionManaged + "# employee note\n[mcp_servers.peer]\ncommand = 'keep this path'\n[model_providers.example]\nbase_url = 'unchanged'\n")
		next, err := Edit("codex", original, map[string]Mode{"sap_send_key": mode, "sap_read_field": Allow})
		if err != nil {
			t.Fatal(mode, err)
		}
		if !bytes.Contains(next, []byte(permissionManaged)) || !bytes.Contains(next, []byte("[mcp_servers.peer]\ncommand = 'keep this path'\n[model_providers.example]\nbase_url = 'unchanged'\n")) {
			t.Fatal("other changed", string(next))
		}
		modes, _, err := Parse("codex", next, []string{"sap_send_key", "sap_read_field"})
		if err != nil || modes["sap_send_key"] != mode || modes["sap_read_field"] != Allow {
			t.Fatal(mode, modes, err, string(next))
		}
		again, err := Edit("codex", next, map[string]Mode{"sap_send_key": mode, "sap_read_field": Allow})
		if err != nil || !bytes.Equal(next, again) {
			t.Fatal("not idempotent", mode, err, string(again))
		}
	}
}

func TestPermissionCodexExistingNative(t *testing.T) {
	raw := []byte(strings.ReplaceAll(permissionManaged+"enabled_tools = ['sap_read_field', 'sap_send_key'] # whitelist\ndisabled_tools = ['sap_read_field', 'sap_legacy'] # retain\ndefault_tools_approval_mode = 'prompt'\n[mcp_servers.\"sap-gui-stable\".tools.sap_read_field]\napproval_mode = 'auto' # note\noutput_token_limit = 987\n[mcp_servers.peer]\ncommand='untouched'\n", "\n", "\r\n"))
	next, err := Edit("codex", raw, map[string]Mode{"sap_read_field": Allow, "sap_send_key": Ask})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(next, []byte("# whitelist\r\n")) || !bytes.Contains(next, []byte(" # note\r\noutput_token_limit = 987\r\n")) || !bytes.Contains(next, []byte("# retain\r\n")) {
		t.Fatal("comment changed", string(next))
	}
	var parsed map[string]any
	if toml.Unmarshal(next, &parsed) != nil {
		t.Fatal("invalid")
	}
	modes, _, err := Parse("codex", next, []string{"sap_read_field", "sap_send_key", "sap_legacy"})
	if err != nil || modes["sap_read_field"] != Allow || modes["sap_send_key"] != Ask || modes["sap_legacy"] != Deny {
		t.Fatal(modes, err)
	}
	if _, err := Edit("codex", raw, map[string]Mode{"sap_other": Allow}); err == nil {
		t.Fatal("whitelist expanded")
	}
	next, err = Edit("codex", next, map[string]Mode{"sap_read_field": Default})
	if err != nil || !bytes.Contains(next, []byte(" # note\r\n")) {
		t.Fatal(err, string(next))
	}
}

func TestPermissionCodexRejectsInvalid(t *testing.T) {
	for _, suffix := range []string{"enabled_tools = true", "disabled_tools = [1]", "default_tools_approval_mode = 'invalid'", "[mcp_servers.sap-gui-stable.tools.sap_read_field]\napproval_mode = true", "[mcp_servers.sap-gui-stable]\ncommand='duplicate'"} {
		if next, err := Edit("codex", []byte(permissionManaged+suffix), map[string]Mode{"sap_read_field": Allow}); err == nil || next != nil {
			t.Fatal("accepted", suffix, err)
		}
	}
	for _, client := range []string{"workbuddy", "claude", "codex"} {
		if _, err := Edit(client, nil, map[string]Mode{"mcp__peer": Allow}); err == nil {
			t.Fatal("invalid name")
		}
		if _, err := Edit(client, nil, map[string]Mode{"sap_read_field": Mode("surprise")}); err == nil {
			t.Fatal("invalid mode")
		}
	}
}

func TestPermissionCodexArrayComments(t *testing.T) {
	for _, original := range []string{
		"['sap_a', 'sap_b', 'sap_c']",
		"[\n # heading\n 'sap_a', # first\n 'sap_b', # middle\n 'sap_c' # last\n]",
		"[\r\n # heading\r\n 'sap_a', # first\r\n 'sap_b', # middle\r\n 'sap_c', # last\r\n]",
	} {
		for mask := 0; mask < 8; mask++ {
			changes := map[string]Mode{}
			for i, name := range []string{"sap_a", "sap_b", "sap_c"} {
				changes[name] = Allow
				if mask&(1<<i) != 0 {
					changes[name] = Deny
				}
			}
			changes["sap_new"] = Deny
			next, err := Edit("codex", []byte(permissionManaged+"disabled_tools = "+original+" # outer\n"), changes)
			if err != nil {
				t.Fatal(mask, err, string(next))
			}
			for _, comment := range []string{"# heading", "# first", "# middle", "# last", "# outer"} {
				if strings.Contains(original+" # outer", comment) && !bytes.Contains(next, []byte(comment)) {
					t.Fatal("comment lost", mask, comment, string(next))
				}
			}
			modes, _, err := Parse("codex", next, []string{"sap_a", "sap_b", "sap_c", "sap_new"})
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range changes {
				if modes[name] != want {
					t.Fatal(name, mask, modes, string(next))
				}
			}
		}
	}
}

func TestPermissionCodexDottedLayout(t *testing.T) {
	for _, original := range []string{
		"mcp_servers.sap-gui-stable.command = 'old.exe'\nmcp_servers.sap-gui-stable.tools.sap_send_key.approval_mode = 'prompt' # retained\n",
		"[mcp_servers]\nsap-gui-stable.command = 'old.exe'\nsap-gui-stable.tools.sap_send_key.approval_mode = 'prompt' # retained\n",
		permissionManaged + "[mcp_servers.sap-gui-stable.tools]\nsap_send_key.approval_mode = 'prompt' # retained\n",
	} {
		next, err := Edit("codex", []byte(original), map[string]Mode{"sap_send_key": Allow, "sap_read_field": Ask, "sap_new": Deny})
		if err != nil {
			t.Fatal(err, string(next))
		}
		modes, _, err := Parse("codex", next, []string{"sap_send_key", "sap_read_field", "sap_new"})
		if err != nil || modes["sap_send_key"] != Allow || modes["sap_read_field"] != Ask || modes["sap_new"] != Deny {
			t.Fatal(modes, err, string(next))
		}
		if !bytes.Contains(next, []byte(" # retained\n")) {
			t.Fatal("comment lost")
		}
		next, err = Edit("codex", next, map[string]Mode{"sap_send_key": Default})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestPermissionJSONNoop(t *testing.T) {
	original := []byte("{\n  \"permissions\": {\"allow\": [\"mcp__sap-gui-stable__sap_a\", \"mcp__peer__tool\"]}\n}\n")
	next, err := Edit("claude", original, map[string]Mode{"sap_a": Allow})
	if err != nil || !bytes.Equal(original, next) {
		t.Fatal("no-op changed source", err, string(next))
	}
}

func TestPermissionJSONDefaultInheritsBroadRules(t *testing.T) {
	original := []byte("{\"permissions\":{\"allow\":[\"mcp__sap-gui-stable__*\"],\"deny\":[\"mcp__sap-gui-stable__sap_read_field\"]}}")
	next, err := Edit("workbuddy", original, map[string]Mode{"sap_read_field": Default, "sap_send_key": Default})
	if err != nil {
		t.Fatal(err)
	}
	modes, warnings, err := Parse("workbuddy", next, []string{"sap_read_field"})
	if err != nil || modes["sap_read_field"] != Default || warnings["sap_read_field"] == "" || !bytes.Contains(next, []byte("mcp__sap-gui-stable__*")) {
		t.Fatal(modes, warnings, err, string(next))
	}
}
