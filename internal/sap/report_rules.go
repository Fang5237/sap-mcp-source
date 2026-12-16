package sap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	ole "github.com/go-ole/go-ole"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Only the local manager can edit this list. No MCP tool writes policy.
type ReportRule struct {
	System, Client, Code, Program string
	Fields                        []string
	Disabled                      bool
}

var systemID = regexp.MustCompile("^[A-Z0-9]{3}$")
var clientID = regexp.MustCompile("^[0-9]{3}$")
var transactionID = regexp.MustCompile("^(/[A-Z0-9_]+/)?[A-Z0-9_]{1,20}$")
var programID = regexp.MustCompile("^[A-Z0-9_/]{1,40}$")
var reportCheck = regexp.MustCompile(`^wnd\[0\]/usr/chk[A-Z][A-Z0-9_]*$`)
var reportFilter = regexp.MustCompile(`^wnd\[0\]/usr/(ctxt|txt)([A-Z][A-Z0-9_]*-(LOW|HIGH)|P_[A-Z0-9_]+)$`)

func (r ReportRule) Key() string { return r.System + " / " + r.Client + " / " + r.Code }
func (r ReportRule) Valid() bool {
	if !systemID.MatchString(r.System) || !clientID.MatchString(r.Client) || !transactionID.MatchString(r.Code) || len(r.Code) > 20 || r.Code == "SESSION_MANAGER" {
		return false
	}
	if r.Program == "" {
		return len(r.Fields) == 0
	}
	if !programID.MatchString(r.Program) || len(r.Fields) == 0 {
		return false
	}
	for _, f := range r.Fields {
		if !reportFilter.MatchString(f) && !reportCheck.MatchString(f) {
			return false
		}
	}
	return true
}
func validRules(rs []ReportRule) bool {
	seen := map[string]bool{}
	for _, r := range rs {
		if !r.Valid() || seen[r.Key()] {
			return false
		}
		seen[r.Key()] = true
	}
	return true
}
func rulesFile() string { return filepath.Join(Home(), "query-reports.json") }
func ReportRules() ([]ReportRule, error) {
	f := rulesFile()
	if !filepath.IsAbs(f) {
		return nil, os.ErrInvalid
	}
	b, e := os.ReadFile(f)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var rs []ReportRule
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if len(b) > 1<<20 || dec.Decode(&rs) != nil || rs == nil || dec.Decode(new(any)) != io.EOF || !validRules(rs) {
		return nil, os.ErrInvalid
	}
	return rs, nil
}
func SaveReportRules(rs []ReportRule) error {
	if !filepath.IsAbs(Home()) || !validRules(rs) {
		return os.ErrInvalid
	}
	if rs == nil {
		rs = []ReportRule{}
	}
	data, e := json.Marshal(rs)
	if e != nil || len(data) > 1<<20 {
		return os.ErrInvalid
	}
	if e = os.MkdirAll(Home(), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(Home(), ".reports-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	closed := f.Close()
	if e != nil {
		return e
	}
	if closed != nil {
		return closed
	}
	return os.Rename(f.Name(), rulesFile())
}
func activeRule(b *binding, code string) (ReportRule, bool) {
	rs, e := ReportRules()
	if e == nil {
		for _, r := range rs {
			if !r.Disabled && r.System == b.id.system && r.Client == b.id.client && r.Code == code {
				return r, true
			}
		}
	}
	return ReportRule{}, false
}
func (r ReportRule) selection(page Result) bool {
	p, _ := page["program"].(string)
	return page["active_window"] == "wnd[0]" && page["transaction"] == r.Code && programID.MatchString(p) && (r.Program == "" || p == r.Program) && fmt.Sprint(page["screen_number"]) == "1000"
}
func hasExecute(b *binding) bool {
	btn, e := find(b.sess, executeReport)
	if e != nil {
		return false
	}
	defer btn.release()
	return text(btn, "Id") == b.id.id+"/"+executeReport && reportExecuteButton(btn)
}

var errCapture = errors.New("请只保留一个空闲、已登录的 SAP 会话，打开标准报表筛选页（屏幕 1000），确认有执行 F8 按钮后重试。")

// InspectCurrentReport runs in a disposable process. No SAP commands or field values.
func InspectCurrentReport() (ReportRule, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if e := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); e != nil && hr(e) != 1 {
		return ReportRule{}, errCapture
	}
	defer ole.CoUninitialize()
	c := newController()
	defer c.drop()
	return c.inspectReport()
}
func (c *controller) inspectReport() (ReportRule, error) {
	rows, _, e := c.connections()
	if e != nil || len(rows) != 1 || rows[0]["session_count"] != 1 {
		return ReportRule{}, errCapture
	}
	ss, ok := rows[0]["sessions"].([]Result)
	if !ok || len(ss) != 1 || ss[0]["logged_in"] != true || ss[0]["available"] != true {
		return ReportRule{}, errCapture
	}
	_, e = c.existing(args{integers: map[string]int{"engine_index": rows[0]["engine_index"].(int), "connection_index": rows[0]["connection_index"].(int)}})
	if e != nil {
		return ReportRule{}, errCapture
	}
	b := c.binding
	if b.id.id != ss[0]["id"] || b.id.system != ss[0]["system"] || b.id.client != ss[0]["client"] {
		return ReportRule{}, errCapture
	}
	page, e := screen(b.sess)
	if e != nil || page["transaction"] != ss[0]["transaction"] {
		return ReportRule{}, errCapture
	}
	r := ReportRule{System: b.id.system, Client: b.id.client, Code: fmt.Sprint(page["transaction"]), Program: fmt.Sprint(page["program"])}
	if !r.selection(page) || !hasExecute(b) {
		return ReportRule{}, errCapture
	}
	area, e := find(b.sess, "wnd[0]/usr")
	if e != nil {
		return ReportRule{}, errCapture
	}
	defer area.release()
	col, count, e := children(area, "Children")
	if e != nil {
		return ReportRule{}, errCapture
	}
	defer col.release()
	for i := 0; i < count; i++ {
		x, e := item(col, i)
		if e != nil {
			return ReportRule{}, errCapture
		}
		id, local := strings.CutPrefix(text(x, "Id"), b.id.id+"/")
		typ := text(x, "Type")
		x.release()
		if local && reportCheck.MatchString(id) && typ == "GuiCheckBox" || local && reportFilter.MatchString(id) && ((strings.HasPrefix(id, "wnd[0]/usr/ctxt") && typ == "GuiCTextField") || (strings.HasPrefix(id, "wnd[0]/usr/txt") && typ == "GuiTextField")) {
			r.Fields = append(r.Fields, id)
		}
	}
	slices.Sort(r.Fields)
	if !r.Valid() || c.check() != nil || c.binding != b {
		return ReportRule{}, errCapture
	}
	last, _, e := c.connections()
	if e != nil || len(last) != 1 || last[0]["session_count"] != 1 || last[0]["engine_index"] != rows[0]["engine_index"] || last[0]["connection_index"] != rows[0]["connection_index"] {
		return ReportRule{}, errCapture
	}
	sessions, ok := last[0]["sessions"].([]Result)
	if !ok || len(sessions) != 1 || sessions[0]["current"] != true || sessions[0]["transaction"] != r.Code {
		return ReportRule{}, errCapture
	}
	end, e := screen(b.sess)
	if e != nil || !r.selection(end) || end["title"] != page["title"] || !hasExecute(b) {
		return ReportRule{}, errCapture
	}
	return r, nil
}
