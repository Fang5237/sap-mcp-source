package sap

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPublishedContract(t *testing.T) {
	legacy := strings.Fields("health_check list_instances list_connections connect connect_existing disconnect get_session_info get_screen_info execute_transaction send_key read_field set_field set_batch_fields press_button select_checkbox read_table")
	extra := strings.Fields("inspect_context wait_for_screen set_multi_selection select_dropdown select_radio select_tab handle_dialog select_table_rows open_table_cell filter_table sort_table select_layout navigate_tree select_menu check_query_fields read_fields get_screen_tree find_control get_status_bar get_popup list_tables get_selection_screen wait_ready get_table_summary export_excel get_export_status cancel_export list_query_templates run_query_template")
	blocked := strings.Fields("set_multi_selection select_dropdown select_radio select_tab handle_dialog select_table_rows open_table_cell filter_table sort_table select_layout navigate_tree select_menu check_query_fields connect execute_transaction send_key set_field set_batch_fields press_button select_checkbox run_query_template")
	specs := map[string]Spec{}
	for _, s := range Tools() {
		specs[s.Name] = s
	}
	for _, short := range append(legacy, extra...) {
		name := "sap_" + short
		spec, ok := specs[name]
		if !ok || !Allowed(name, false) {
			t.Fatal(name)
		}
		deny := false
		for _, b := range blocked {
			if short == b {
				deny = true
			}
		}
		if Allowed(name, true) == deny {
			t.Fatal(name, "mode")
		}
		for _, bad := range []string{"confirmed", "already_confirmed", "unexpected"} {
			raw, _ := json.Marshal(Result{bad: true})
			if _, err := parse(Request{name, raw}); err == nil {
				t.Fatal(name, bad)
			}
		}
		if spec.Schema["additionalProperties"] != false {
			t.Fatal(name)
		}
		delete(specs, name)
	}
	if len(specs) != 0 {
		t.Fatal(specs)
	}
}
