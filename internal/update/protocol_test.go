package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCenterResult(t *testing.T) {
	const valid = `{"ok":true,"client":"codex","arch":"386","installed_version":"2.1.0","restart_required":true,"status":"restart_required"}`
	check := func(s string, err error) error {
		_, err = centerResult([]byte(s), err, "codex", "386", "2.1.0")
		return err
	}
	if check(valid, nil) != nil || check(valid, errors.New("exit")) == nil {
		t.Fatal("exit status")
	}
	for _, s := range []string{"", valid + valid, "{}", strings.ReplaceAll(valid, "codex", "claude"), strings.ReplaceAll(valid, "386", "amd64"), strings.ReplaceAll(valid, "2.1.0", "2.0.5"), strings.ReplaceAll(valid, "true", "false")} {
		if check(s, nil) == nil {
			t.Fatal(s)
		}
	}
}
func TestRecoveryReceipt(t *testing.T) {
	ok := []byte(`{"client":"workbuddy","arch":"386","ok":true,"installed_version":"2.1.2","status":"restart_required","restart_required":true,"repaired":true}`)
	receipt, err := centerResult(ok, nil, "workbuddy", "auto", "2.1.2")
	if err != nil || !receipt.Repaired || receipt.Arch != "386" || receipt.Installed != "2.1.2" {
		t.Fatal(receipt, err)
	}
	failed := []byte(`{"client":"workbuddy","ok":false,"stage":"preflight","error":"conflict","error_code":"CONFIG_CONFLICT","retryable":false}`)
	_, err = centerResult(failed, errors.New("exit 1"), "workbuddy", "auto", "2.1.2")
	detail := ErrorDetails(err)
	if detail["error_code"] != "CONFIG_CONFLICT" || detail["stage"] != "preflight" || detail["retryable"] != false {
		t.Fatal(err, detail)
	}
}

func TestRedirects(t *testing.T) {
	req := func(s string) *http.Request {
		r, e := http.NewRequest("GET", s, nil)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	via := []*http.Request{req(Asset("2.1.0"))}
	good := req("https://release-assets.githubusercontent.com/file?x=1")
	if client.CheckRedirect(good, via) != nil || client.CheckRedirect(good, []*http.Request{req(Site)}) == nil {
		t.Fatal("redirect source")
	}
	for _, s := range []string{"http://release-assets.githubusercontent.com/file", "https://release-assets.githubusercontent.com.example.org/file", "https://user@release-assets.githubusercontent.com/file", "https://release-assets.githubusercontent.com:444/file"} {
		if client.CheckRedirect(req(s), via) == nil {
			t.Fatal(s)
		}
	}
}
func TestNetworkFailure(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	old := client.Transport
	defer func() { client.Transport = old }()
	client.Transport = transport(func(r *http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	m := Manifest{Version: "2.1.0", URL: Asset("2.1.0"), Size: 10}
	if Install(context.Background(), "codex", "386", "2.0.5", m) == nil || Status("codex").Stage != "failed" || Status("claude").Stage != "idle" {
		t.Fatal("network failure")
	}
}

// Optional integration probe uses only a locally built center and a disposable profile.
func TestLocalCenter(t *testing.T) {
	path := os.Getenv("SAP_TEST_LOCAL_CENTER")
	if path == "" {
		t.Skip("requires built center")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	hash := sha256.Sum256(b)
	root := t.TempDir()
	for _, key := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA", "HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "TEMP", "TMP"} {
		t.Setenv(key, root)
	}
	old := client.Transport
	defer func() { client.Transport = old }()
	fixture := os.Getenv("SAP_TEST_SIGNED_FIXTURE")
	if fixture == "" {
		t.Fatal("signed fixture missing")
	}
	raw, e := os.ReadFile(filepath.Join(fixture, "latest.json"))
	if e != nil {
		t.Fatal(e)
	}
	sig, e := os.ReadFile(filepath.Join(fixture, "latest.json.sig"))
	if e != nil {
		t.Fatal(e)
	}
	var expected Manifest
	if json.Unmarshal(raw, &expected) != nil || expected.SHA256 != hex.EncodeToString(hash[:]) {
		t.Fatal("wrong fixture")
	}
	calls := 0
	client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		var data []byte
		switch r.URL.String() {
		case Site + "latest.json":
			data = raw
		case Site + "latest.json.sig":
			data = sig
		case expected.URL:
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://release-assets.githubusercontent.com/test"}}, Body: http.NoBody}, nil
		case "https://release-assets.githubusercontent.com/test":
			data = b
		default:
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	m, e := Check(context.Background(), true)
	if e != nil {
		t.Fatal(e)
	}
	if cached, err := Check(context.Background(), false); err != nil || cached != m || calls != 2 {
		t.Fatal("cache", err, calls)
	}
	if _, e = Apply(context.Background(), m, "codex", "386", true, func(string) {}); e != nil {
		t.Fatal(e)
	}
	if calls != 4 {
		t.Fatal("redirect", calls)
	}
	if _, e = Apply(context.Background(), m, "codex", "386", true, func(string) {}); e == nil {
		t.Fatal("duplicate bootstrap")
	}
}
