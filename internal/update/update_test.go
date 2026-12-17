package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestRelease(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	old := client.Transport
	defer func() { client.Transport = old }()
	file := []byte("fixture")
	sum := sha256.Sum256(file)
	m := Manifest{"2.1.10", Asset("2.1.10"), int64(len(file)), hex.EncodeToString(sum[:]), time.Now(), "test"}
	raw, _ := json.Marshal(m)
	sig := ed25519.Sign(key, raw)
	if _, e := Verify(raw, sig); e == nil {
		t.Fatal("untrusted key")
	}
	if _, e := verify(raw, sig, pub); e != nil {
		t.Fatal(e)
	}
	if _, e := verify(append(raw, 32), sig, pub); e == nil {
		t.Fatal("tamper")
	}
	for _, url := range []string{"http://example.com", Asset("2.1.9"), Asset(m.Version) + "?file"} {
		bad := m
		bad.URL = url
		b, _ := json.Marshal(bad)
		if _, e := verify(b, ed25519.Sign(key, b), pub); e == nil {
			t.Fatal(url)
		}
	}
	if !Newer("2.1.10", "2.1.9") || Newer("2.1.0", "2.1.0") || Newer("2.1.0", "2.2.0") || Newer("3.0.0-rc", "2.1.0") {
		t.Fatal("semver")
	}
	for _, data := range [][]byte{file, file[:3], []byte("corrupt"), append(file, 1)} {
		client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != m.URL {
				t.Fatal(r.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
		})
		dir := t.TempDir()
		_, e := download(context.Background(), m, dir)
		items, _ := os.ReadDir(dir)
		if (e == nil) != bytes.Equal(data, file) || e != nil && len(items) != 0 {
			t.Fatal(data, e)
		}
	}
	if err := Snooze("codex", m.Version); err != nil {
		t.Fatal(err)
	}
	if d, err := NoticeDelay("codex", m.Version); err != nil || d <= 0 {
		t.Fatal(d, err)
	}
	if d, err := NoticeDelay("claude", m.Version); err != nil || d != 0 {
		t.Fatal(d, err)
	}
	release, e := acquire("apply")
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	if _, e = acquire("apply"); e == nil {
		t.Fatal("duplicate install")
	}
}
