package permissions

import "testing"

func TestAllToolsNativeMatrix(t *testing.T) {
	var names []string
	for _, tool := range Catalog() {
		names = append(names, tool.Name)
	}
	for _, client := range []string{"workbuddy", "claude", "codex"} {
		t.Run(client, func(t *testing.T) {
			data := []byte("{}")
			if client == "codex" {
				data = []byte("[mcp_servers.sap-gui-stable]" + string(rune(10)))
			}
			for _, mode := range []Mode{Ask, Allow, Deny, Default, Allow, Ask, Default} {
				changes := map[string]Mode{}
				for _, name := range names {
					changes[name] = mode
				}
				next, err := Edit(client, data, changes)
				if err != nil {
					t.Fatal(mode, err)
				}
				parsed, warnings, err := Parse(client, next, names)
				if err != nil || len(warnings) > 0 {
					t.Fatal(mode, warnings, err)
				}
				for _, name := range names {
					if parsed[name] != mode {
						t.Fatalf("%s got %s want %s", name, parsed[name], mode)
					}
				}
				data = next
			}
		})
	}
}
