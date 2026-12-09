package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"

	"golang.org/x/crypto/acme/autocert"

	"github.com/tangoui/godesk/internal/core/rendezvous"
	"github.com/tangoui/godesk/web"
)

func webTLS(cfg serverConfig) (*tls.Config, func(string) bool, error) {
	if cfg.WebACME != "" {
		if err := prepareWebACMECache(cfg.WebACMECache); err != nil {
			return nil, nil, fmt.Errorf("prepare web ACME cache: %w", err)
		}
		matchesHost := func(host string) bool {
			return strings.EqualFold(strings.TrimSuffix(host, "."), cfg.WebACME)
		}
		manager := &autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(cfg.WebACMECache), HostPolicy: autocert.HostWhitelist(cfg.WebACME)}
		config := manager.TLSConfig()
		config.MinVersion = tls.VersionTLS12
		config.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if !matchesHost(hello.ServerName) {
				return nil, errors.New("TLS server name does not match web-acme")
			}
			return manager.GetCertificate(hello)
		}
		return config, matchesHost, nil
	}
	current, err := loadWebKeyPair(cfg.WebCert, cfg.WebKey)
	if err != nil {
		return nil, nil, fmt.Errorf("load web TLS certificate: %w", err)
	}
	var mu sync.Mutex
	config := &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			mu.Lock()
			defer mu.Unlock()
			cert, key, err := webKeyPairInfo(cfg.WebCert, cfg.WebKey)
			if err == nil && (!sameWebFile(current.cert, cert) || !sameWebFile(current.key, key)) {
				// The files can be copied one at a time. Keep serving the
				// last valid pair and retry on the next handshake.
				if pair, err := loadWebKeyPair(cfg.WebCert, cfg.WebKey); err == nil {
					current = pair
				}
			}
			return current.pair, nil
		},
	}
	return config, func(host string) bool {
		mu.Lock()
		leaf := current.pair.Leaf
		mu.Unlock()
		return leaf.VerifyHostname(host) == nil
	}, nil
}

type webKeyPair struct {
	pair      *tls.Certificate
	cert, key os.FileInfo
}

func webKeyPairInfo(certPath, keyPath string) (cert, key os.FileInfo, err error) {
	cert, err = os.Stat(certPath)
	if err != nil {
		return nil, nil, err
	}
	key, err = os.Stat(keyPath)
	return cert, key, err
}

func sameWebFile(old, current os.FileInfo) bool {
	return os.SameFile(old, current) && old.Size() == current.Size() && old.ModTime().Equal(current.ModTime())
}

func loadWebKeyPair(certPath, keyPath string) (webKeyPair, error) {
	cert, key, err := webKeyPairInfo(certPath, keyPath)
	if err != nil {
		return webKeyPair{}, err
	}
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return webKeyPair{}, err
	}
	if pair.Leaf == nil {
		pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return webKeyPair{}, err
		}
	}
	return webKeyPair{pair: &pair, cert: cert, key: key}, nil
}

func prepareWebACMECache(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".write-check-*")
	if err != nil {
		return err
	}
	closeErr := file.Close()
	return errors.Join(closeErr, os.Remove(file.Name()))
}

func separateWebHandler(cfg serverConfig, broker *rendezvous.Server, matchesHost func(string) bool) http.Handler {
	signaling := broker.WebSignaling(cfg.WebToken)
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/web", func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if !matchesHost(host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		signaling.ServeHTTP(w, r)
	})
	mux.Handle("/healthz", broker)
	mux.Handle("/", web.Handler(web.Config{WebToken: cfg.WebToken != ""}))
	return mux
}
