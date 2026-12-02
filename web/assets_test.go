package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAssetContentEncoding(t *testing.T) {
	handler := Handler(Config{})
	request := func(method, path, accept string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://desk.example.test"+path, nil)
		req.Header.Set("Accept-Encoding", accept)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	files, err := bundle.ReadDir("dist/assets")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".js") && !strings.HasSuffix(file.Name(), ".css") {
			continue
		}
		path := "/assets/" + file.Name()
		raw := request(http.MethodGet, path, "")
		gz := request(http.MethodGet, path, "br;q=0, GZIP;q=0.7")
		if gz.Code != http.StatusOK || gz.Header().Get("Content-Encoding") != "gzip" ||
			gz.Header().Get("Vary") != "Accept-Encoding" ||
			gz.Header().Get("Content-Type") != raw.Header().Get("Content-Type") ||
			gz.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Fatalf("gzip response for %s: %d %v", path, gz.Code, gz.Header())
		}
		reader, err := gzip.NewReader(gz.Body)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || !bytes.Equal(body, raw.Body.Bytes()) {
			t.Fatalf("gzip body for %s differs from identity: %v", path, err)
		}
		head := request(http.MethodHead, path, "gzip, br")
		if head.Code != http.StatusOK || head.Header().Get("Content-Encoding") != "br" ||
			head.Header().Get("Content-Length") == "" || head.Body.Len() != 0 {
			t.Fatalf("Brotli HEAD for %s: %d %v", path, head.Code, head.Header())
		}
		if sidecar := request(http.MethodGet, path+".br", ""); sidecar.Code != http.StatusNotFound {
			t.Fatalf("direct sidecar access: %d", sidecar.Code)
		}
	}
	index := request(http.MethodGet, "/", "gzip")
	if index.Header().Get("Content-Encoding") != "gzip" || index.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("index response: %v", index.Header())
	}
}
