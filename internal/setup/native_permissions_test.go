package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestNativePermissionsSurviveUpgradeAndRollback(t *testing.T) {
	env := sandbox(t)
	original := map[string][]byte{}
	for _, client := range Clients {
		b, err := os.ReadFile(env.Files[client])
		if err != nil {
			t.Fatal(err)
		}
		if client != "codex" {
			b = bytes.Replace(b, []byte(`{"key":`), []byte(`{"permissions":{"allow":["mcp__sap-gui-stable__sap_health_check"],"ask":["mcp__sap-gui-stable__sap_send_key"],"deny":["mcp__other__private"]},"key":`), 1)
			if err := os.WriteFile(env.Files[client], b, 0600); err != nil {
				t.Fatal(err)
			}
		}
		original[client] = b
	}
	settings := filepath.Join(filepath.Dir(env.Root), "client-settings.json")
	settingsData := []byte(`{"permissions":{"allow":["mcp__sap-gui-stable__sap_set_field"],"ask":["mcp__sap-gui-stable__sap_press_button"],"deny":["mcp__private__save"]},"other":19}`)
	if err := os.WriteFile(settings, settingsData, 0600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source")
	install := func(content string) string {
		t.Helper()
		if err := os.WriteFile(source, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		path, err := env.Apply("install", Clients, source)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	one := install("first version")
	codex, err := os.ReadFile(env.Files["codex"])
	if err != nil {
		t.Fatal(err)
	}
	permissions := `# Native client permissions
enabled_tools = ["sap_health_check", "sap_send_key"]
disabled_tools = [
  "sap_press_button",
]
default_tools_approval_mode = "prompt"
[mcp_servers."sap-gui-stable".tools.sap_health_check]
approval_mode = "auto"
output_token_limit = 512
[mcp_servers."sap-gui-stable".tools.sap_send_key]
approval_mode = "prompt"
`
	peer := `[mcp_servers.peer]
command = "peer-program"
disabled_tools = ["peer_save"]
[mcp_servers.peer.tools.peer_read]
approval_mode = "auto"
`
	codex = append(codex, []byte(permissions+peer)...)
	if err := os.WriteFile(env.Files["codex"], codex, 0600); err != nil {
		t.Fatal(err)
	}
	two := install("second version")
	upgraded, err := os.ReadFile(env.Files["codex"])
	want := bytes.Replace(codex, []byte(block(one)), []byte(block(two)), 1)
	if err != nil || !bytes.Equal(upgraded, want) {
		t.Fatal("client permissions changed on upgrade", err)
	}
	if _, err := env.Apply("rollback", Clients, ""); err != nil {
		t.Fatal(err)
	}
	rolledBack, err := os.ReadFile(env.Files["codex"])
	if err != nil || !bytes.Equal(rolledBack, codex) {
		t.Fatal("client permissions changed on rollback", err)
	}
	if err := env.Status(Clients); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Apply("uninstall", Clients, ""); err != nil {
		t.Fatal(err)
	}
	for _, client := range Clients {
		got, err := os.ReadFile(env.Files[client])
		want := original[client]
		if client == "codex" {
			want = append(bytes.Clone(want), []byte(peer)...)
		}
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("unrelated settings changed on uninstall", client, err)
		}
	}
	if got, err := os.ReadFile(settings); err != nil || !bytes.Equal(got, settingsData) {
		t.Fatal("native client settings changed", err)
	}
}

func TestCodexPermissionConflictsStopWithoutWrites(t *testing.T) {
	for _, suffix := range []string{
		`disabled_tools = true`,
		`default_tools_approval_mode = "bypass"`,
		`[mcp_servers.sap-gui-stable.tools.sap_send_key]
enabled = true`,
		`[mcp_servers.sap-gui-stable.tools.sap_send_key]
approval_mode = "prompt"
unexpected = true`,
	} {
		data := []byte(block("program") + "\n" + suffix + "\n")
		for _, target := range []string{"", "program", "upgrade"} {
			if got, err := editCodex(data, "program", target); err != conflict || got != nil {
				t.Fatal("invalid native settings accepted", suffix, target, err)
			}
		}
	}
	data := []byte(block("program") + "\ndisabled_tools = [\"sap_send_key\"]\n")
	data = bytes.Replace(data, []byte(`command = "program"`), []byte(`command = "other"`), 1)
	if _, err := editCodex(data, "program", "upgrade"); err != conflict {
		t.Fatal("same-name transport conflict accepted", err)
	}
}

func TestCodexUninstallParsesTablesInsideValues(t *testing.T) {
	peer := `[mcp_servers.peer]
command = "peer-program"
note = '''
[mcp_servers.sap-gui-stable.tools.sap_send_key]
literal text only
'''
`
	data := []byte(block("program") + "\n" + peer)
	got, err := editCodex(data, "program", "")
	var parsed map[string]any
	if err != nil || strings.Contains(string(got), begin) || toml.Unmarshal(got, &parsed) != nil || !bytes.Equal(got, []byte(peer)) {
		t.Fatal("unrelated multiline string changed", err)
	}
}

func TestCodexPermissionsBeforeManagedBlock(t *testing.T) {
	const native = "[mcp_servers.sap-gui-stable.tools.sap_send_key]\napproval_mode = \"prompt\"\n"
	const peer = "[mcp_servers.other]\ncommand = \"other\"\n"
	for _, original := range []string{native + peer + block("program"), native + block("program") + "\n" + peer} {
		got, err := editCodex([]byte(original), "program", "")
		if err != nil || string(got) != peer {
			t.Fatalf("uninstall changed unrelated configuration: %q, %v", got, err)
		}
	}
}
