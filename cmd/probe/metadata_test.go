package main

import (
	"errors"
	"sap-gui-stable/internal/sap"
	"testing"
)

func TestMetadata(t *testing.T) {
	for _, scenario := range []string{"ok", "wrong system", "wrong client", "busy", "multiple", "malformed", "changed", "info error", "occupied", "closed"} {
		t.Run(scenario, func(t *testing.T) {
			binds, releases, owner := 0, 0, 0
			peer := func(n int) metadataCall {
				return func(name string, args sap.Result, expected string) (sap.Result, error) {
					s := sap.Result{"system": "TST", "client": "001", "id": "session", "transaction": "MENU", "index": float64(0), "logged_in": true, "available": true, "in_use": false}
					switch name {
					case "sap_list_connections":
						row := sap.Result{"engine_index": float64(0), "connection_index": float64(0), "sessions": []any{s}, "session_count": float64(1)}
						switch scenario {
						case "wrong system":
							s["system"] = "other"
						case "wrong client":
							s["client"] = "999"
						case "busy":
							s["available"] = false
						case "multiple":
							row["sessions"] = []any{s, s}
						case "malformed":
							delete(row, "engine_index")
						}
						return sap.Result{"connections": []any{row}}, nil
					case "sap_connect_existing":
						if owner != 0 {
							if expected != "SESSION_IN_USE" || owner == n {
								t.Fatal("unexpected contention")
							}
							if scenario == "occupied" {
								return nil, errors.New("lock check failed")
							}
							return nil, nil
						}
						owner = n
						binds++
						if scenario == "changed" {
							s["transaction"] = "other"
						}
						return s, nil
					case "sap_get_session_info":
						if scenario == "info error" {
							return nil, errors.New("interrupted")
						}
						return s, nil
					case "sap_disconnect":
						if owner != n {
							t.Fatal("wrong release")
						}
						owner = 0
						releases++
						return sap.Result{"disconnected": true, "closed": scenario == "closed"}, nil
					default:
						t.Fatalf("unexpected tool %s", name)
						return nil, nil
					}
				}
			}
			err := metadataCheck(peer(1), peer(2), "TST", "001")
			want := 0
			switch scenario {
			case "ok":
				want = 2
			case "changed", "info error", "occupied", "closed":
				want = 1
			}
			if (err == nil) != (scenario == "ok") || binds != want || releases != binds || owner != 0 {
				t.Fatalf("err=%v binds=%d releases=%d", err, binds, releases)
			}
		})
	}
}
