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

	"golang.org/x/crypto/acme/autocert"

	"github.com/tangoui/kkdesk/internal/rendezvous"
	"github.com/tangoui/kkdesk/web"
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
	pair, err := tls.LoadX509KeyPair(cfg.WebCert, cfg.WebKey)
	if err != nil {
		return nil, nil, fmt.Errorf("load web TLS certificate: %w", err)
	}
	leaf := pair.Leaf
	if leaf == nil {
		leaf, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return nil, nil, fmt.Errorf("parse web TLS certificate: %w", err)
		}
	}
	config := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	return config, func(host string) bool { return leaf.VerifyHostname(host) == nil }, nil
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
