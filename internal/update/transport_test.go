package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func downloadFixture() (Manifest, []byte) {
	data := []byte("verified installation center")
	hash := sha256.Sum256(data)
	return Manifest{Version: "2.1.2", URL: Asset("2.1.2"), SHA256: hex.EncodeToString(hash[:]), Size: int64(len(data))}, data
}

func fastDownloadPolicy() downloadPolicy {
	return downloadPolicy{budget: time.Second, idle: 100 * time.Millisecond, delays: []time.Duration{time.Millisecond, time.Millisecond}}
}

func installTransport(t *testing.T, fn transport) {
	t.Helper()
	old := client.Transport
	client.Transport = fn
	t.Cleanup(func() { client.Transport = old })
}

func checkNoDownloads(t *testing.T, dir string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("temporary downloads remain: %v %v", files, err)
	}
}

func TestDownloadRetriesFreshFilesAndVerifies(t *testing.T) {
	m, data := downloadFixture()
	dir := t.TempDir()
	calls := 0
	var paths []string
	installTransport(t, func(req *http.Request) (*http.Response, error) {
		calls++
		files, err := filepath.Glob(filepath.Join(dir, "SAP-MCP-*.exe"))
		if err != nil || len(files) != 1 {
			t.Fatalf("attempt did not create exactly one temporary file: %v %v", files, err)
		}
		for _, old := range paths {
			if files[0] == old {
				t.Fatal("retry reused the partial file")
			}
		}
		paths = append(paths, files[0])
		switch calls {
		case 1:
			return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
		case 2:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data[:4]))}, nil
		default:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
		}
	})
	p, err := downloadWithPolicy(context.Background(), m, dir, fastDownloadPolicy())
	if err != nil || calls != 3 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	got, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(data, got) {
		t.Fatal("retry returned partial or unverified file", err)
	}
}

func TestDownloadPermanentFailuresDoNotRetry(t *testing.T) {
	m, data := downloadFixture()
	for _, tc := range []struct {
		name   string
		code   string
		body   []byte
		status int
		length int64
	}{
		{"http forbidden", "HTTP_ERROR", nil, 403, 0},
		{"wrong hash", "HASH_MISMATCH", bytes.Repeat([]byte("x"), len(data)), 200, 0},
		{"oversized body", "SIZE_MISMATCH", append(data, 'x'), 200, 0},
		{"oversized header", "SIZE_MISMATCH", nil, 200, m.Size + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			installTransport(t, func(req *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: tc.status, ContentLength: tc.length, Body: io.NopCloser(bytes.NewReader(tc.body))}, nil
			})
			dir := t.TempDir()
			_, err := downloadWithPolicy(context.Background(), m, dir, fastDownloadPolicy())
			details := ErrorDetails(err)
			if calls != 1 || details["error_code"] != tc.code || details["retryable"] != false || details["attempts"] != 1 {
				t.Fatalf("calls=%d err=%v details=%v", calls, err, details)
			}
			checkNoDownloads(t, dir)
		})
	}
}

func TestDownloadFailureContainsCountsAndSafeDiagnostics(t *testing.T) {
	m, data := downloadFixture()
	calls := 0
	installTransport(t, func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data[:3]))}, nil
	})
	dir := t.TempDir()
	_, err := downloadWithPolicy(context.Background(), m, dir, fastDownloadPolicy())
	d := ErrorDetails(err)
	if calls != 3 || d["error_code"] != "DOWNLOAD_INTERRUPTED" || d["attempts"] != 3 || d["expected_bytes"] != m.Size || d["actual_bytes"] != int64(3) {
		t.Fatalf("calls=%d err=%v details=%v", calls, err, d)
	}
	checkNoDownloads(t, dir)
	secret := "https://user:password@release-assets.githubusercontent.com/file?token=secret"
	installTransport(t, func(req *http.Request) (*http.Response, error) { return nil, errors.New(secret) })
	_, err = downloadWithPolicy(context.Background(), m, dir, downloadPolicy{budget: time.Second, idle: time.Second})
	j, _ := json.Marshal(ErrorDetails(err))
	if strings.Contains(err.Error()+string(j), "password") || strings.Contains(err.Error()+string(j), "token=") {
		t.Fatal("transport credentials leaked", err)
	}
}

type slowReader struct {
	ctx   context.Context
	data  []byte
	delay time.Duration
}

func (r *slowReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	timer := time.NewTimer(r.delay)
	defer timer.Stop()
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	case <-timer.C:
	}
	p[0], r.data = r.data[0], r.data[1:]
	return 1, nil
}

func (*slowReader) Close() error { return nil }

func TestDownloadIdleTimeoutAndActiveSlowTransfer(t *testing.T) {
	m, data := downloadFixture()
	for _, stall := range []bool{false, true} {
		t.Run(map[bool]string{false: "active transfer", true: "stalled transfer"}[stall], func(t *testing.T) {
			calls := 0
			idle := 60 * time.Millisecond
			installTransport(t, func(req *http.Request) (*http.Response, error) {
				calls++
				delay := 5 * time.Millisecond
				if stall {
					delay = time.Second
				}
				return &http.Response{StatusCode: 200, Body: &slowReader{req.Context(), bytes.Clone(data), delay}}, nil
			})
			dir := t.TempDir()
			_, err := downloadWithPolicy(context.Background(), m, dir, downloadPolicy{time.Second, idle, []time.Duration{time.Millisecond, time.Millisecond}})
			if stall {
				if err == nil || calls != 3 || ErrorDetails(err)["error_code"] != "DOWNLOAD_TIMEOUT" {
					t.Fatalf("calls=%d err=%v", calls, err)
				}
				checkNoDownloads(t, dir)
			} else if err != nil || calls != 1 {
				t.Fatalf("active transfer should outlive idle duration: calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestDownloadTotalBudgetAndCancellation(t *testing.T) {
	m, _ := downloadFixture()
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "budget", true: "caller cancellation"}[cancel], func(t *testing.T) {
			calls := 0
			installTransport(t, func(req *http.Request) (*http.Response, error) {
				calls++
				<-req.Context().Done()
				return nil, req.Context().Err()
			})
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			budget := 20 * time.Millisecond
			want := "DOWNLOAD_TIMEOUT"
			if cancel {
				stop()
				want = "CANCELLED"
			}
			dir := t.TempDir()
			_, err := downloadWithPolicy(ctx, m, dir, downloadPolicy{budget, time.Second, []time.Duration{time.Millisecond, time.Millisecond}})
			if err == nil || ErrorDetails(err)["error_code"] != want || calls > 1 {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			checkNoDownloads(t, dir)
		})
	}
}

type diskFailure struct{}

func (diskFailure) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestDownloadLocalFailuresAndUntrustedRedirects(t *testing.T) {
	m, data := downloadFixture()
	installTransport(t, func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	err := fetchWithIdle(context.Background(), m.URL, m.Size, diskFailure{}, "download_center", time.Second)
	if ErrorDetails(err)["error_code"] != "FILE_WRITE_ERROR" || ErrorDetails(err)["retryable"] != false {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "missing")
	_, err = downloadWithPolicy(context.Background(), m, dir, fastDownloadPolicy())
	if ErrorDetails(err)["error_code"] != "FILE_CREATE_ERROR" {
		t.Fatal(err)
	}
	installTransport(t, func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://untrusted.example/file?secret=value"}}, Body: http.NoBody}, nil
	})
	dir = t.TempDir()
	_, err = downloadWithPolicy(context.Background(), m, dir, fastDownloadPolicy())
	if ErrorDetails(err)["error_code"] != "UNTRUSTED_URL" || ErrorDetails(err)["attempts"] != 1 {
		t.Fatal(err)
	}
	checkNoDownloads(t, dir)
}

func TestManifestFetchRetryDoesNotAppendPartialResponse(t *testing.T) {
	calls := 0
	installTransport(t, func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: 200, Body: &partialReadError{remaining: []byte("incomplete")}}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("complete"))}, nil
	})
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := fetch(ctx, Site+"latest.json", 32768, &out); err != nil || out.String() != "complete" || calls != 2 {
		t.Fatalf("calls=%d out=%q err=%v", calls, out.String(), err)
	}
}

type partialReadError struct{ remaining []byte }

func (r *partialReadError) Read(p []byte) (int, error) {
	if len(r.remaining) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, r.remaining)
	r.remaining = r.remaining[n:]
	return n, nil
}
func (*partialReadError) Close() error { return nil }

func TestCertificateAndSignatureFailuresArePermanent(t *testing.T) {
	m, _ := downloadFixture()
	calls := 0
	installTransport(t, func(req *http.Request) (*http.Response, error) {
		calls++
		return nil, x509.UnknownAuthorityError{}
	})
	dir := t.TempDir()
	_, err := downloadWithPolicy(context.Background(), m, dir, fastDownloadPolicy())
	if calls != 1 || ErrorDetails(err)["error_code"] != "TLS_VERIFICATION_FAILED" || ErrorDetails(err)["retryable"] != false {
		t.Fatal(calls, err)
	}
	checkNoDownloads(t, dir)
	_, err = Verify([]byte("{}"), nil)
	if ErrorDetails(err)["error_code"] != "SIGNATURE_INVALID" || ErrorDetails(err)["stage"] != "verify_manifest" || ErrorDetails(err)["retryable"] != false {
		t.Fatal(err)
	}
}
