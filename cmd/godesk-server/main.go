// godesk-server provides device rendezvous and TURN for GoDesk.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/tangoui/godesk/internal/core/rendezvous"
	"github.com/tangoui/godesk/web"
)

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		log.Fatal(err)
	}
}

func run(args []string) error {
	cfg, err := parseConfig(args)
	if err != nil {
		return err
	}

	token, secret := os.Getenv("GODESK_SERVER_TOKEN"), os.Getenv("GODESK_TURN_SECRET")
	if len(token) < 32 || len(secret) < 32 || token == secret {
		return errors.New("set distinct GODESK_SERVER_TOKEN and GODESK_TURN_SECRET values of at least 32 characters")
	}
	if cfg.WebToken == token {
		return errors.New("web-token must be different from GODESK_SERVER_TOKEN")
	}
	ip := net.ParseIP(cfg.PublicIP).To4()
	if ip == nil || cfg.MinPort < 1024 || cfg.MaxPort < cfg.MinPort || cfg.MaxPort > 65535 {
		return errors.New("provide -turn-public-ip and a valid UDP relay port range")
	}
	var tlsConfig *tls.Config
	switch {
	case cfg.Identity != "":
		if cfg.Cert != "" || cfg.Key != "" {
			return errors.New("tls-identity cannot be combined with tls-cert or tls-key")
		}
		if cfg.TURNHost == "" {
			cfg.TURNHost = ip.String()
		}
		if !ip.Equal(net.ParseIP(cfg.TURNHost)) {
			return errors.New("TURN TLS must use the public IP with tls-identity")
		}
		var publicKey string
		tlsConfig, publicKey, err = rendezvous.LoadOrCreateIdentity(cfg.Identity)
		if err != nil {
			return fmt.Errorf("load TLS identity: %w", err)
		}
		log.Printf("godesk server public key: %s", publicKey)
	case cfg.ACME != "":
		manager := &autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(cfg.ACMECache), HostPolicy: autocert.HostWhitelist(cfg.ACME)}
		tlsConfig = manager.TLSConfig()
		tlsConfig.MinVersion = tls.VersionTLS12
		if cfg.TURNHost == "" {
			cfg.TURNHost = cfg.ACME
		}
	case cfg.Cert != "" || cfg.Key != "":
		pair, err := tls.LoadX509KeyPair(cfg.Cert, cfg.Key)
		if err != nil {
			return err
		}
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
		if cfg.TURNHost == "" {
			cfg.TURNHost = ip.String()
			if pair.Leaf != nil && len(pair.Leaf.DNSNames) > 0 && !strings.HasPrefix(pair.Leaf.DNSNames[0], "*.") {
				cfg.TURNHost = pair.Leaf.DNSNames[0]
			}
		}
	default:
		host, _, err := net.SplitHostPort(cfg.Listen)
		if err != nil || (host != "localhost" && !net.ParseIP(host).IsLoopback()) {
			return errors.New("signaling without TLS must listen on loopback for local testing or a TLS reverse proxy")
		}
	}
	if cfg.TURNTLSListen != "" && (tlsConfig == nil || cfg.TURNHost == "") {
		return errors.New("TURN TLS requires a certificate and -turn-host")
	}
	var browserTLS *tls.Config
	var matchesWebHost func(string) bool
	if cfg.WebListen != "" {
		browserTLS, matchesWebHost, err = webTLS(cfg)
		if err != nil {
			return err
		}
	}
	relay, err := startRelay(cfg, ip, tlsConfig, secret)
	if err != nil {
		return fmt.Errorf("start TURN: %w", err)
	}
	defer relay.Close()
	broker, err := newBroker(cfg, ip, relay, token, secret)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	servers := []*http.Server{newHTTPServer(cfg.Listen, serverHandler(cfg, broker), tlsConfig)}
	if cfg.WebListen != "" {
		servers = append(servers, newHTTPServer(cfg.WebListen, separateWebHandler(cfg, broker, matchesWebHost), browserTLS))
	}
	log.Printf("godesk signaling on %s, TURN UDP on %s, relay range %d–%d", cfg.Listen, relay.UDPAddr, cfg.MinPort, cfg.MaxPort)
	if relay.TCPAddr != nil {
		log.Printf("godesk TURN TCP on %s", relay.TCPAddr)
	}
	if cfg.webEnabled() {
		log.Printf("godesk browser controller enabled, TURN TLS on %s", relay.TLSAddr)
	} else if cfg.WebListen != "" {
		log.Printf("godesk browser controller on separate HTTPS listener %s", cfg.WebListen)
	} else if cfg.Identity != "" {
		log.Print("godesk browser controller disabled: add -web-listen with a browser-trusted certificate to use it in IP public-key mode")
	}
	return serveHTTP(ctx, servers)
}

func newHTTPServer(addr string, handler http.Handler, config *tls.Config) *http.Server {
	return &http.Server{
		Addr: addr, Handler: handler, TLSConfig: config,
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
	}
}

func serveHTTP(ctx context.Context, servers []*http.Server) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Bind both addresses before serving so a bad second address fails startup.
	listeners := make([]net.Listener, 0, len(servers))
	for _, server := range servers {
		listener, err := net.Listen("tcp", server.Addr)
		if err != nil {
			return fmt.Errorf("listen for HTTP on %s: %w", server.Addr, err)
		}
		defer listener.Close()
		listeners = append(listeners, listener)
	}
	errs := make(chan error, len(servers))
	for i, server := range servers {
		server.BaseContext = func(net.Listener) context.Context { return ctx }
		go func(server *http.Server, listener net.Listener) {
			var err error
			if server.TLSConfig != nil {
				err = server.ServeTLS(listener, "", "")
			} else {
				err = server.Serve(listener)
			}
			errs <- err
		}(server, listeners[i])
	}
	var err error
	select {
	case err = <-errs:
		cancel()
	case <-ctx.Done():
	}
	shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	for _, server := range servers {
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func startRelay(cfg serverConfig, ip net.IP, tlsConfig *tls.Config, secret string) (*rendezvous.Relay, error) {
	if cfg.TURNListen == "" {
		cfg.TURNListen = ":0"
	}
	tcpListen := cfg.TURNTCPListen
	tlsListen := cfg.TURNTLSListen
	automaticTLS := cfg.webEnabled() && tlsListen == ""
	if automaticTLS {
		tlsListen = "0.0.0.0:5349"
		if tcpListenerPort(cfg.Listen) == 5349 {
			tlsListen = "0.0.0.0:0"
		}
	}
	if (cfg.Identity != "" || cfg.webEnabled()) && tcpListen == "" {
		cfg.TURNTLSListen = tlsListen
		tcpListen = defaultMobileTURNTCPListen(cfg)
	}
	return rendezvous.StartRelay(rendezvous.RelayConfig{
		UDPAddr: cfg.TURNListen, TCPAddr: tcpListen, TLSAddr: tlsListen, TLS: turnTLS(tlsConfig),
		FallbackTCP: cfg.webEnabled() && cfg.TURNTCPListen == "", FallbackTLS: automaticTLS,
		BindIP: cfg.RelayBind, PublicIP: ip, MinPort: uint16(cfg.MinPort), MaxPort: uint16(cfg.MaxPort), Secret: secret,
	})
}

func serverHandler(cfg serverConfig, broker *rendezvous.Server) http.Handler {
	if !cfg.webEnabled() {
		return broker
	}
	mux := http.NewServeMux()
	mux.Handle("/v1/signal", broker)
	mux.Handle("/healthz", broker)
	mux.Handle("/v1/web", broker.WebSignaling(cfg.WebToken))
	mux.Handle("/", web.Handler(web.Config{WebToken: cfg.WebToken != ""}))
	return mux
}

func turnTLS(config *tls.Config) *tls.Config {
	if config == nil {
		return nil
	}
	config = config.Clone()
	config.NextProtos = nil
	return config
}

func defaultMobileTURNTCPListen(cfg serverConfig) string {
	host, port, _ := net.SplitHostPort(cfg.TURNListen)
	udpPort, _ := net.LookupPort("udp", port)
	signalingPort := tcpListenerPort(cfg.Listen)
	tlsPort := tcpListenerPort(cfg.TURNTLSListen)
	if udpPort == 0 || (udpPort != signalingPort && udpPort != tlsPort) {
		return cfg.TURNListen
	}
	// Keep the existing signaling and TURN TLS ports when they share the UDP port number.
	fallback := 3479
	for fallback == signalingPort || fallback == tlsPort {
		fallback++
	}
	return net.JoinHostPort(host, strconv.Itoa(fallback))
}

func tcpListenerPort(address string) int {
	_, port, _ := net.SplitHostPort(address)
	n, _ := net.LookupPort("tcp", port)
	return n
}

func newBroker(cfg serverConfig, ip net.IP, relay *rendezvous.Relay, token, secret string) (*rendezvous.Server, error) {
	udp := net.JoinHostPort(ip.String(), strconv.Itoa(relay.UDPAddr.(*net.UDPAddr).Port))
	turnUDP := "turn:" + udp + "?transport=udp"
	urls := []string{"stun:" + udp, turnUDP}
	if relay.TLSAddr != nil {
		tlsAddr := net.JoinHostPort(cfg.TURNHost, strconv.Itoa(relay.TLSAddr.(*net.TCPAddr).Port))
		urls = append(urls, "turns:"+tlsAddr+"?transport=tcp")
	}
	opts := rendezvous.ServerOptions{MaxConnections: cfg.MaxConnections, CredentialTTL: time.Duration(cfg.CredentialTTL)}
	opts.WebGuestExcludeTURNTLS = cfg.WebListen != ""
	if relay.TCPAddr != nil {
		tcp := net.JoinHostPort(ip.String(), strconv.Itoa(relay.TCPAddr.(*net.TCPAddr).Port))
		turnTCP := "turn:" + tcp + "?transport=tcp"
		if cfg.Identity != "" {
			opts.MobileGuestTURNURLs = []string{turnUDP, turnTCP}
		}
		if cfg.webEnabled() || cfg.WebListen != "" {
			opts.WebGuestTURNURLs = []string{turnTCP}
		}
	}
	broker, err := rendezvous.NewServerWithOptions(token, secret, urls, opts)
	if err != nil {
		return nil, err
	}
	broker.RelayOnly = cfg.RelayOnly
	return broker, nil
}
