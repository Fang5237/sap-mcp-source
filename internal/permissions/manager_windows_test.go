package permissions

import (
	"sap-gui-stable/internal/sap"
	"testing"
)

func TestCatalogParity(t *testing.T) {
	specs := sap.ToolsForMode(false)
	if len(specs) != 45 || len(sap.ToolsForMode(true)) != 24 || len(Catalog()) != 45 {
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
		if len(m) != 45 {
			t.Fatal(p)
		}
		for name, mode := range m {
			if p == "严格只读" && !sap.Allowed(name, true) && mode != Deny {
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
