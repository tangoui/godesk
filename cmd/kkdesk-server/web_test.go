package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tangoui/kkdesk/internal/rendezvous"
)

func TestWebCertificateModes(t *testing.T) {
	const token = "test-service-token-with-sufficient-length"
	broker, err := rendezvous.NewServer(token, "test-turn-secret-with-sufficient-length", []string{"turn:127.0.0.1:3478"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want int
	}{
		{nil, http.StatusNotFound},
		{[]string{"-tls-identity", "identity.pem"}, http.StatusNotFound},
		{[]string{"-tls-cert", "cert.pem", "-tls-key", "key.pem", "-web-token", "separate"}, http.StatusOK},
		{[]string{"-acme", "desk.example.com", "-web-token", "separate"}, http.StatusOK},
	} {
		cfg, err := parseConfig(tc.args)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		serverHandler(cfg, broker).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://desk.example.com/app-config.json", nil))
		if rec.Code != tc.want {
			t.Fatalf("%v: got %d want %d", tc.args, rec.Code, tc.want)
		}
		if tc.want == http.StatusOK {
			var info map[string]bool
			if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil || len(info) != 2 || !info["webToken"] || info["lan"] {
				t.Fatalf("web config %s: %v", rec.Body, err)
			}
			csp := rec.Header().Get("Content-Security-Policy")
			if !strings.Contains(csp, "connect-src 'self' wss://desk.example.com") || !strings.Contains(csp, "script-src 'self'") {
				t.Fatalf("CSP = %q", csp)
			}
		}
	}
	if _, err := parseConfig([]string{"-acme", "desk.example.com", "-tls-identity", "identity.pem"}); err == nil {
		t.Fatal("accepted conflicting certificate choices")
	}
}
