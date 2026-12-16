package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"sap-gui-stable/internal/sap"
)

// This check never requests screen content, status messages or SAP actions.
type metadataCall func(string, sap.Result, string) (sap.Result, error)
type target struct {
	system, client, id, transaction string
	engine                          float64
}

var mismatch = errors.New("expected one available authorized SAP session with unchanged identity")

func selected(r sap.Result, system, client string) (target, error) {
	rows, _ := r["connections"].([]any)
	if len(rows) != 1 {
		return target{}, mismatch
	}
	row, _ := rows[0].(sap.Result)
	sessions, _ := row["sessions"].([]any)
	engine, valid := row["engine_index"].(float64)
	if len(sessions) != 1 || !valid || engine < 0 || engine != float64(int(engine)) || row["connection_index"] != float64(0) || row["session_count"] != float64(1) {
		return target{}, mismatch
	}
	s, _ := sessions[0].(sap.Result)

	id, _ := s["id"].(string)
	tx, ok := s["transaction"].(string)
	if s["index"] != float64(0) || s["logged_in"] != true || s["available"] != true || s["in_use"] != false || s["system"] != system || s["client"] != client || id == "" || !ok {
		return target{}, mismatch
	}
	return target{system, client, id, tx, engine}, nil
}
func (t target) args() sap.Result {
	return sap.Result{"engine_index": t.engine, "connection_index": 0, "session_index": 0}
}
func (t target) matches(r sap.Result) bool {
	return r["system"] == t.system && r["client"] == t.client && r["transaction"] == t.transaction
}
func (t target) bind(call, other metadataCall) (err error) {
	bound, err := call("sap_connect_existing", t.args(), "")
	if err != nil {
		return err
	}
	defer func() {
		released, e := call("sap_disconnect", nil, "")
		if e != nil || released["disconnected"] != true || released["closed"] != false {
			err = errors.Join(err, errors.New("could not verify external session release"))
		}
	}()
	if !t.matches(bound) {
		return mismatch
	}
	info, e := call("sap_get_session_info", nil, "")
	if e != nil {
		return e
	}
	if !t.matches(info) {
		return mismatch
	}
	if other != nil {
		_, err = other("sap_connect_existing", t.args(), "SESSION_IN_USE")
	}
	return err
}
func metadataCheck(a, b metadataCall, system, client string) error {
	var first target
	for stage := 0; stage < 3; stage++ {
		for _, call := range []metadataCall{a, b} {
			r, e := call("sap_list_connections", nil, "")
			if e != nil {
				return e
			}
			s, e := selected(r, system, client)
			if e != nil {
				return e
			}
			if first.id == "" {
				first = s
			} else if s != first {
				return mismatch
			}
		}
		if stage == 0 {
			if e := first.bind(a, b); e != nil {
				return e
			}
		} else if stage == 1 {
			if e := first.bind(b, nil); e != nil {
				return e
			}
		}
	}
	return nil
}
func runMetadata(paths []string, system, client string) error {
	if len(paths) != 2 || strings.TrimSpace(system) == "" || strings.TrimSpace(client) == "" {
		return errors.New("metadata requires -system, -client and two service paths")
	}
	dir, e := os.MkdirTemp("", "sap-meta-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	home := filepath.Join(dir, "SAPGUIStable")
	if e = os.Mkdir(home, 0700); e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(home, "readonly"), nil, 0600); e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var peers []metadataCall
	for _, path := range paths {
		exe, e := filepath.Abs(path)
		if e != nil {
			return e
		}
		cmd := exec.CommandContext(ctx, exe, "serve")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "LOCALAPPDATA="+dir, "USERPROFILE="+dir, "APPDATA="+dir, "HOME="+dir)
		cli := mcp.NewClient(&mcp.Implementation{Name: "SAP-metadata-check", Version: sap.Version}, nil)
		session, e := cli.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if e != nil {
			return errors.New("cannot start metadata probe")
		}
		defer session.Close()
		if session.InitializeResult().ServerInfo.Version != sap.Version {
			return errors.New("unexpected service version")
		}
		list, e := session.ListTools(ctx, nil)
		if e != nil || len(list.Tools) != 22 {
			return errors.New("expected read-only service")
		}
		seen := map[string]bool{}
		for _, v := range list.Tools {
			if seen[v.Name] || !sap.Allowed(v.Name, true) {
				return errors.New("unexpected read-only tool")
			}
			seen[v.Name] = true
		}
		peers = append(peers, probe{ctx, session}.call)
	}
	if e = metadataCheck(peers[0], peers[1], system, client); e != nil {
		return e
	}
	fmt.Println("PASS metadata only, exclusive binding and external session release")
	return nil
}
