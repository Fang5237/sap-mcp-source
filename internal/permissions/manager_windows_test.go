package permissions

import (
	"sap-gui-stable/internal/sap"
	"testing"
)

func TestCatalogParity(t *testing.T) {
	specs := sap.Tools()
	if len(specs) != 48 || len(Catalog()) != 48 {
		t.Fatal("tool count")
	}
	names := map[string]bool{}
	for _, s := range specs {
		names[s.Name] = true
	}
	for _, item := range Catalog() {
		if !names[item.Name] || item.Label == "" || item.Description == "" || item.Group == "" {
			t.Fatal(item)
		}
		delete(names, item.Name)
	}
	for _, p := range []string{"推荐配置", "严格只读", "查询优先", "跟随客户端"} {
		m := Preset(p)
		if len(m) != 48 {
			t.Fatal(p)
		}
		for name, mode := range m {
			if p == "严格只读" && !viewTool(name) && mode != Deny {
				t.Fatal(name)
			}
			if p == "跟随客户端" && mode != Default {
				t.Fatal(name)
			}
		}
	}
	for _, name := range []string{"sap_press_button", "sap_send_key"} {
		if Preset("推荐配置")[name] != Ask {
			t.Fatal(name)
		}
	}
}

func TestClientPresetCounts(t *testing.T) {
	for name, want := range map[string]map[Mode]int{
		"推荐配置": {Allow: 22, Ask: 26}, "查询优先": {Allow: 23, Ask: 25}, "严格只读": {Allow: 21, Deny: 27}, "跟随客户端": {Default: 48},
	} {
		got := map[Mode]int{}
		for _, m := range Preset(name) {
			got[m]++
		}
		for mode, n := range want {
			if got[mode] != n {
				t.Fatalf("%s: got %v, want %v", name, got, want)
			}
		}
	}
}

func TestUpdatePresets(t *testing.T) {
	for _, tool := range []string{"sap_check_update", "sap_install_update", "sap_update_status"} {
		for preset, mode := range map[string]Mode{"推荐配置": Ask, "查询优先": Ask, "严格只读": Deny, "跟随客户端": Default} {
			if got := Preset(preset)[tool]; got != mode {
				t.Errorf("%s %s: %v, want %v", preset, tool, got, mode)
			}
		}
	}
}
