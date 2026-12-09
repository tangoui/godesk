//go:build linux && !android

package openh264

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestInstallNeedsConsent(t *testing.T) {
	pkg := packages["arm64"]
	var requests int
	client := &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		requests++
		return nil, errors.New("offline")
	})}
	for _, consent := range []bool{false, true} {
		_, err := install(context.Background(), t.TempDir(), pkg, client, func(context.Context) bool { return consent })
		if err == nil || (consent && !strings.Contains(err.Error(), "联网")) {
			t.Fatalf("consent=%t: %v", consent, err)
		}
		if (!consent && requests != 0) || (consent && requests != 1) {
			t.Fatalf("consent=%t, requests=%d", consent, requests)
		}
	}
}

func TestInstallChecksArchive(t *testing.T) {
	pkg := packages["amd64"]
	client := &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("corrupt"))}, nil
	})}
	dir := t.TempDir()
	_, err := install(context.Background(), dir, pkg, client, func(context.Context) bool { return true })
	if err == nil || !strings.Contains(err.Error(), "校验") {
		t.Fatalf("install: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, pkg.name)); !os.IsNotExist(err) {
		t.Fatalf("invalid library appears in the cache: %v", err)
	}
}

func TestInstallCacheIsShared(t *testing.T) {
	packed, err := base64.StdEncoding.DecodeString("QlpoOTFBWSZTWV3CqD8AAAFBgAAQAyAWQCAAIgaaehDAjO1eBBdyRThQkF3CqD8=")
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("fixture\n")
	pkg := release{name: "fixture.so", archiveHash: sha256.Sum256(packed), libraryHash: sha256.Sum256(content)}
	var requests, approvals atomic.Int32
	client := &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(packed))}, nil
	})}
	dir := t.TempDir()
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			p, err := install(context.Background(), dir, pkg, client, func(context.Context) bool { approvals.Add(1); return true })
			if err != nil {
				t.Error(err)
				return
			}
			if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, content) {
				t.Errorf("cached file = %q, %v", got, err)
			}
		})
	}
	wg.Wait()
	if requests.Load() != 1 || approvals.Load() != 1 {
		t.Errorf("requests=%d approvals=%d", requests.Load(), approvals.Load())
	}
}
