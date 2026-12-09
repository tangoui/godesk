package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/pion/webrtc/v4"

	"github.com/tangoui/godesk/internal/core/pairing"
	"github.com/tangoui/godesk/internal/core/rendezvous"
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

func TestSeparateWebListenerSharesPinnedRegistrations(t *testing.T) {
	const token = "test-service-token-with-sufficient-length"
	const secret = "test-turn-secret-with-sufficient-length"
	const webToken = "separate-web-password"
	cert, key, roots := webTestCertificate(t, "localhost")
	cfg, err := parseConfig([]string{
		"-tls-identity", filepath.Join(t.TempDir(), "identity.pem"), "-turn-public-ip", "127.0.0.1", "-turn-host", "127.0.0.1",
		"-turn-listen", "127.0.0.1:0", "-turn-tls-listen", "127.0.0.1:0", "-relay-bind", "127.0.0.1",
		"-web-listen", "127.0.0.1:0", "-web-tls-cert", cert, "-web-tls-key", key, "-web-token", webToken,
	})
	if err != nil {
		t.Fatal(err)
	}
	pinnedTLS, publicKey, err := rendezvous.LoadOrCreateIdentity(cfg.Identity)
	if err != nil {
		t.Fatal(err)
	}
	browserTLS, matchesHost, err := webTLS(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP(cfg.PublicIP)
	relay, err := startRelay(cfg, ip, pinnedTLS, secret)
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	broker, err := newBroker(cfg, ip, relay, token, secret)
	if err != nil {
		t.Fatal(err)
	}
	native := httptest.NewUnstartedServer(serverHandler(cfg, broker))
	native.TLS = pinnedTLS
	native.StartTLS()
	defer native.Close()
	browser := httptest.NewUnstartedServer(separateWebHandler(cfg, broker, matchesHost))
	browser.TLS = browserTLS
	browser.StartTLS()
	defer browser.Close()
	browserURL := strings.Replace(browser.URL, "127.0.0.1", "localhost", 1)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	for path, want := range map[string]int{"/": 200, "/app-config.json": 200, "/healthz": 200, "/v1/signal": 404} {
		resp, err := client.Get(browserURL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("browser GET %s: got %d want %d", path, resp.StatusCode, want)
		}
	}
	hostConfig := rendezvous.Config{URL: native.URL, Token: token, PublicKey: publicKey}
	pinnedDialer, err := hostConfig.TURNProxy()
	if err != nil {
		t.Fatal(err)
	}
	pinnedTransport := &http.Transport{DialTLSContext: func(_ context.Context, network, address string) (net.Conn, error) {
		return pinnedDialer.Dial(network, address)
	}}
	defer pinnedTransport.CloseIdleConnections()
	pinnedClient := &http.Client{Transport: pinnedTransport, Timeout: 5 * time.Second}
	for _, path := range []string{"/", "/v1/web"} {
		resp, err := pinnedClient.Get(native.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("IP GET %s: got %d want 404", path, resp.StatusCode)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	identity, err := pairing.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	host, err := rendezvous.RegisterIdentityWithWeb(ctx, hostConfig, identity, true)
	if err != nil {
		t.Fatal(err)
	}
	defer host.CloseNow()

	nativeCode := rendezvous.NewCode()
	nativeHost, err := rendezvous.Register(ctx, hostConfig, nativeCode)
	if err != nil {
		t.Fatal(err)
	}
	defer nativeHost.CloseNow()
	nativeGuest, err := rendezvous.Join(ctx, hostConfig, nativeCode)
	if err != nil {
		t.Fatal(err)
	}
	nativeGuest.Close()
	stunURL := "stun:" + relay.UDPAddr.String()
	udpURL := "turn:" + relay.UDPAddr.String() + "?transport=udp"
	tlsURL := "turns:" + relay.TLSAddr.String() + "?transport=tcp"
	if got := iceURLs(nativeGuest.ICE); !slices.Equal(got, []string{stunURL, udpURL, tlsURL}) {
		t.Fatalf("IP guest ICE: %v", got)
	}

	endpoint := "wss" + strings.TrimPrefix(browserURL, "https") + "/v1/web"
	for _, header := range []http.Header{
		{"Origin": []string{native.URL}},
		{"Origin": []string{"https://other.example"}, "Host": []string{"other.example"}},
	} {
		conn, reply, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: client, HTTPHeader: header, Host: header.Get("Host")})
		if conn != nil {
			conn.CloseNow()
		}
		if err == nil || reply == nil || reply.StatusCode != http.StatusForbidden {
			t.Fatalf("accepted foreign web origin or host: %v, %v", reply, err)
		}
	}
	conn, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": []string{browserURL}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, map[string]string{"type": "web_join", "code": identity.DeviceCode(), "webToken": webToken}); err != nil {
		t.Fatal(err)
	}
	var ready struct {
		Type string
		ICE  []webrtc.ICEServer
	}
	if err := wsjson.Read(ctx, conn, &ready); err != nil {
		t.Fatal(err)
	}
	tcpURL := "turn:" + relay.TCPAddr.String() + "?transport=tcp"
	if got := iceURLs(ready.ICE); ready.Type != "ready" || !slices.Equal(got, []string{stunURL, udpURL, tcpURL}) {
		t.Fatalf("browser join: %s, ICE %v", ready.Type, got)
	}
}

func TestWebACMERequiresWritableCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := serverConfig{WebACME: "desk.example.com", WebACMECache: path}
	if _, _, err := webTLS(cfg); err == nil {
		t.Fatal("web ACME accepted a file as its cache directory")
	}
	cfg.WebACMECache = filepath.Join(dir, "cache")
	config, matchesHost, err := webTLS(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !matchesHost("DESK.example.com") || matchesHost("other.example.com") || !slices.Contains(config.NextProtos, "acme-tls/1") {
		t.Fatalf("expected the requested host and TLS-ALPN-01 support")
	}
	if info, err := os.Stat(cfg.WebACMECache); err != nil || !info.IsDir() {
		t.Fatalf("web ACME cache was not created: %v", err)
	}
}

func TestWebTLSReloadsCertificateAndHost(t *testing.T) {
	cert, key, roots := webTestCertificate(t, "localhost")
	newCert, newKey, newRoots := webTestCertificate(t, "renewed.example.test")
	config, matchesHost, err := webTLS(serverConfig{WebCert: cert, WebKey: key})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !matchesHost(r.Host) {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	server.TLS = config
	server.StartTLS()
	defer server.Close()
	check := func(name string, roots *x509.CertPool, host string, status int) {
		t.Helper()
		transport := &http.Transport{TLSClientConfig: &tls.Config{ServerName: name, RootCAs: roots}}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
		req, err := http.NewRequest(http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("host %q: got %d, want %d", host, resp.StatusCode, status)
		}
	}
	check("localhost", roots, "localhost", http.StatusOK)
	if err := os.Rename(newCert, cert); err != nil {
		t.Fatal(err)
	}
	check("localhost", roots, "localhost", http.StatusOK)
	if err := os.Rename(newKey, key); err != nil {
		t.Fatal(err)
	}
	check("renewed.example.test", newRoots, "renewed.example.test", http.StatusOK)
	check("renewed.example.test", newRoots, "localhost", http.StatusForbidden)
}

func webTestCertificate(t *testing.T, name string) (cert, key string, roots *x509.CertPool) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	roots = x509.NewCertPool()
	roots.AddCert(authority)
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		DNSNames: []string{name}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, authority, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cert, key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	for _, file := range []struct {
		path, kind string
		der        []byte
	}{{cert, "CERTIFICATE", leafDER}, {key, "PRIVATE KEY", privateDER}} {
		if err := os.WriteFile(file.path, pem.EncodeToMemory(&pem.Block{Type: file.kind, Bytes: file.der}), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return cert, key, roots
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
