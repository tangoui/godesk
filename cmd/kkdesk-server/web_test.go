package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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

func TestWebDefaultTURNDoesNotTakeLegacySignalingPort(t *testing.T) {
	tlsConfig, _, err := rendezvous.LoadOrCreateIdentity(filepath.Join(t.TempDir(), "identity.pem"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parseConfig([]string{"-listen", ":5349", "-tls-cert", "cert.pem", "-tls-key", "key.pem",
		"-turn-listen", "127.0.0.1:0", "-relay-bind", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	relay, err := startRelay(cfg, net.IPv4(127, 0, 0, 1), tlsConfig, "test-turn-secret-with-sufficient-length")
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	if relay.TLSAddr == nil || relay.TLSAddr.(*net.TCPAddr).Port == 5349 || relay.TCPAddr == nil {
		t.Fatalf("automatic TURN conflicts with legacy HTTPS: TCP=%v TLS=%v", relay.TCPAddr, relay.TLSAddr)
	}
}
