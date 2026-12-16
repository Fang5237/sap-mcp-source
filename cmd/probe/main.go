// Command probe performs an allowlisted, read-only end-to-end stdio check.
// It deliberately never logs SAP data, captions, user names or client IDs.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"sap-gui-stable/internal/sap"
)

type probe struct {
	ctx     context.Context
	session *mcp.ClientSession
}

func (p probe) call(name string, args sap.Result, expect string) (sap.Result, error) {
	if args == nil {
		args = sap.Result{}
	}
	switch name {
	case "sap_health_check", "sap_list_connections", "sap_get_session_info", "sap_get_screen_info", "sap_disconnect", "sap_connect_existing", "sap_list_instances":
	default:
		return nil, errors.New("not in probe allowlist")
	}
	res, e := p.session.CallTool(p.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if e != nil {
		return nil, fmt.Errorf("protocol error in %s", name)
	}
	return validateResult(res, name, expect)
}

func validateResult(res *mcp.CallToolResult, name, expect string) (sap.Result, error) {
	var r sap.Result
	if len(res.Content) != 1 {
		return nil, fmt.Errorf("invalid content for %s", name)
	}
	t, ok := res.Content[0].(*mcp.TextContent)
	if !ok || json.Unmarshal([]byte(t.Text), &r) != nil {
		return nil, fmt.Errorf("invalid text for %s", name)
	}
	if res.StructuredContent == nil {
		return nil, errors.New("missing structured content")
	}
	if expect != "" {
		if !res.IsError || r["code"] != expect || r["terminal"] != true || r["next_action"] != "stop" {
			return nil, fmt.Errorf("%s expected %s got %v", name, expect, r["code"])
		}
	} else if res.IsError || r["ok"] != true {
		return nil, fmt.Errorf("%s failed (%v, %v)", name, r["code"], r["hresult"])
	}
	fmt.Println("PASS", name, expect)
	return r, nil
}

// Only inspect the two synthetic calls made in the probe's private profile.
func checkClientAudit() error {
	paths, err := filepath.Glob(filepath.Join(sap.Home(), "audit", "*.jsonl"))
	if err != nil {
		return err
	}
	want := map[string]string{"sap_get_screen_info": "NOT_CONNECTED", "sap_connect_existing": "INVALID_ARGUMENT"}
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		lines := bufio.NewScanner(f)
		for lines.Scan() {
			var e struct {
				Tool, Code         string
				Source             string `json:"authorization_source"`
				Approved, Rejected int
			}
			if json.Unmarshal(lines.Bytes(), &e) != nil || want[e.Tool] == "" || want[e.Tool] != e.Code || e.Source != "client" || e.Approved != 0 || e.Rejected != 0 {
				return errors.New("unexpected client authorization audit event")
			}
			delete(want, e.Tool)
		}
		if err := lines.Err(); err != nil {
			return err
		}
	}
	if len(want) != 0 {
		return errors.New("missing client authorization audit events")
	}
	fmt.Println("PASS isolated client authorization audit, no local approvals")
	return nil
}
func run(exe string, live bool) error {
	if !live {
		dir, e := os.MkdirTemp("", "sap-probe-*")
		if e != nil {
			return e
		}
		defer os.RemoveAll(dir)
		prev := os.Getenv("LOCALAPPDATA")
		defer os.Setenv("LOCALAPPDATA", prev)
		if e = os.Setenv("LOCALAPPDATA", dir); e != nil {
			return e
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	start := func() (probe, error) {
		cli := mcp.NewClient(&mcp.Implementation{Name: "SAP-read-only-check", Version: sap.Version}, nil)
		child := exec.Command(exe, "serve")
		child.Dir = os.TempDir()
		session, e := cli.Connect(ctx, &mcp.CommandTransport{Command: child}, nil)
		return probe{ctx, session}, e
	}
	a, e := start()
	if e != nil {
		return e
	}
	defer a.session.Close()
	list, e := a.session.ListTools(ctx, nil)
	if e != nil {
		return e
	}
	names := map[string]bool{}
	for _, t := range list.Tools {
		names[t.Name] = true
	}
	if len(list.Tools) != len(sap.VisibleTools()) {
		return fmt.Errorf("unexpected tool count: %d", len(list.Tools))
	}
	for _, spec := range sap.VisibleTools() {
		if !names[spec.Name] {
			return fmt.Errorf("missing %s", spec.Name)
		}
	}
	fmt.Println("PASS initialize, tools/list", len(names), a.session.InitializeResult().ProtocolVersion)
	if _, e = a.call("sap_get_screen_info", nil, "NOT_CONNECTED"); e != nil {
		return e
	}
	if _, e = a.call("sap_connect_existing", sap.Result{"session_index": -1}, "INVALID_ARGUMENT"); e != nil {
		return e
	}
	if !live {
		if e = checkClientAudit(); e != nil {
			return e
		}
		if e = os.MkdirAll(sap.Home(), 0700); e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(sap.Home(), "readonly"), []byte("1"), 0600); e != nil {
			return e
		}
		denied, e := a.session.CallTool(ctx, &mcp.CallToolParams{Name: "sap_run_query_template", Arguments: sap.Result{"template_id": "selection_overview"}})
		if e != nil {
			return e
		}
		if _, e = validateResult(denied, "sap_run_query_template", "READ_ONLY"); e != nil {
			return fmt.Errorf("mode switch failed: %w", e)
		}
		locked, e := start()
		if e != nil {
			return e
		}
		defer locked.session.Close()
		ro, e := locked.session.ListTools(ctx, nil)
		if e != nil || len(ro.Tools) != 24 {
			return fmt.Errorf("read-only tools")
		}
		for _, v := range ro.Tools {
			if !sap.Allowed(v.Name, true) {
				return fmt.Errorf("blocked tool registered")
			}
		}
		fmt.Println("PASS live mode switch and read-only list", len(ro.Tools))
		return nil
	}
	if _, e = a.call("sap_health_check", nil, ""); e != nil {
		return e
	}
	if _, e = a.call("sap_list_instances", nil, ""); e != nil {
		return e
	}
	r, e := a.call("sap_list_connections", nil, "")
	if e != nil {
		return e
	}
	var pick sap.Result
	for _, row := range r["connections"].([]any) {
		conn := row.(sap.Result)
		for _, entry := range conn["sessions"].([]any) {
			sess := entry.(sap.Result)
			if sess["available"] == true && sess["logged_in"] == true {
				if pick != nil {
					return errors.New("multiple sessions, no implicit selection")
				}
				pick = sap.Result{"engine_index": conn["engine_index"], "connection_index": conn["connection_index"], "session_index": sess["index"]}
			}
		}
	}
	if pick == nil {
		return errors.New("no free logged-in session")
	}
	bound, e := a.call("sap_connect_existing", pick, "")
	if e != nil {
		return e
	}
	info, e := a.call("sap_get_session_info", nil, "")
	if e != nil {
		return e
	}
	screen, e := a.call("sap_get_screen_info", nil, "")
	if e != nil {
		return e
	}
	for _, k := range []string{"system", "client", "transaction"} {
		if info[k] != bound[k] || info[k] == nil {
			return errors.New("identity changed")
		}
	}
	if screen["active_window"] == nil || screen["transaction"] != info["transaction"] {
		return errors.New("screen not consistent")
	}
	b, e := start()
	if e != nil {
		return e
	}
	defer b.session.Close()
	if _, e = b.call("sap_connect_existing", pick, "SESSION_IN_USE"); e != nil {
		return e
	}
	rel, e := a.call("sap_disconnect", nil, "")
	if e != nil {
		return e
	}
	if rel["closed"] != false {
		return errors.New("external window close flag incorrect")
	}
	if _, e = b.call("sap_connect_existing", pick, ""); e != nil {
		return e
	}
	if _, e = b.call("sap_disconnect", nil, ""); e != nil {
		return e
	}
	return nil
}
func main() {
	metadata := flag.Bool("metadata", false, "check two services against a single existing test session without screen reads")
	system := flag.String("system", "", "expected test system for -metadata")
	client := flag.String("client", "", "expected SAP client for -metadata")
	live := flag.Bool("live", false, "read current session without interacting with SAP controls")
	flag.Parse()
	if *metadata && !*live {
		if err := runMetadata(flag.Args(), *system, *client); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *metadata || *system != "" || *client != "" {
		flag.Usage()
		os.Exit(2)
	}
	if flag.NArg() != 1 {
		fmt.Println("probe [-live] <path-to-exe>")
		os.Exit(2)
	}
	if e := run(flag.Arg(0), *live); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
