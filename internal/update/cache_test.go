package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSignedFeedCache(t *testing.T) {
	dir := os.Getenv("SAP_TEST_SIGNED_FIXTURE")
	if dir == "" {
		t.Skip("signed public or rehearsal feed needed")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	files := map[string][]byte{}
	for _, name := range []string{"latest.json", "latest.json.sig"} {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		files[Site+name] = b
	}
	expected, err := Verify(files[Site+"latest.json"], files[Site+"latest.json.sig"])
	if err != nil {
		t.Fatal(err)
	}
	previous := client.Transport
	defer func() { client.Transport = previous }()
	count := 0
	offline := false
	client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		count++
		data, ok := files[req.URL.String()]
		if !ok || req.Method != "GET" || req.Body != nil {
			t.Fatalf("unexpected request %v", req.URL)
		}
		if offline {
			return nil, errors.New("offline")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	ctx := context.Background()
	check := func(manual bool, want int) {
		t.Helper()
		m, e := Check(ctx, manual)
		if e != nil || m.Version != expected.Version || count != want {
			t.Fatalf("manual=%v calls=%d want=%d err=%v", manual, count, want, e)
		}
	}
	for i := 0; i < 4; i++ {
		check(false, 2)
	}
	check(true, 4)
	d, e := root()
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(d, "latest.cache")
	read := func() []byte {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	original := read()
	offline = true
	if _, e := Check(ctx, true); e == nil || ErrorDetails(e)["attempts"] != 3 || count != 7 || !bytes.Equal(read(), original) {
		t.Fatal("offline refresh did not stop after three attempts with the original cache", e, count)
	}
	check(false, 7)
	offline = false
	var c cache
	if err := json.Unmarshal(original, &c); err != nil {
		t.Fatal(err)
	}
	put := func() {
		b, e := json.Marshal(c)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(p, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	c.Checked = time.Now().Add(-25 * time.Hour)
	put()
	check(false, 9)
	c.Checked = time.Now()
	c.Sig[0] ^= 1
	put()
	check(false, 11)
	unlock, e := acquire("check")
	if e != nil {
		t.Fatal(e)
	}
	_, blocked := Check(ctx, false)
	unlock()
	if blocked == nil || count != 11 {
		t.Fatal("duplicate check while locked")
	}
	check(false, 11)
	t.Log("four automatic callers shared one fetch; manual refresh, offline preservation, expiration, tamper and lock verified")
}
