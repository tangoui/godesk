package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServerConfigPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	data := `{"listen":"127.0.0.1:9090","tls-identity":"identity.pem","turn-public-ip":"203.0.113.10","turn-tcp-listen":":3479","relay-only":true,"max-signaling-connections":80,"turn-credential-ttl":"2h"}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-config", path, "-listen", "127.0.0.1:9191", "-turn-tcp-listen=:3480", "-relay-only=false"},
		{"-listen", "127.0.0.1:9191", "-turn-tcp-listen=:3480", "-relay-only=false", "-config=" + path},
	} {
		cfg, err := parseConfig(args)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Listen != "127.0.0.1:9191" || cfg.RelayOnly || cfg.PublicIP != "203.0.113.10" ||
			cfg.TURNTCPListen != ":3480" || cfg.MinPort != 49160 || cfg.MaxConnections != 80 || time.Duration(cfg.CredentialTTL) != 2*time.Hour {
			t.Fatalf("unexpected configuration: %+v", cfg)
		}
	}
}

func TestServerConfigRejectsInvalidValues(t *testing.T) {
	for _, data := range []string{
		`{"max-signal-connections":80}`,
		`{"max-signaling-connections":0}`,
		`{"turn-credential-ttl":"tomorrow"}`,
		`{"turn-credential-ttl":"0s"}`,
		`{"turn-credential-ttl":null}`,
		`{"turn-tcp-listen":":3479"}`,
		`{} {}`,
	} {
		path := filepath.Join(t.TempDir(), "server.json")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := parseConfig([]string{"-config", path}); err == nil {
			t.Errorf("accepted invalid configuration %s", data)
		}
	}
}

func TestSeparateWebConfig(t *testing.T) {
	identity := filepath.Join(t.TempDir(), "identity.pem")
	base := []string{"-tls-identity", identity, "-turn-public-ip", "203.0.113.10", "-listen", ":8443"}
	cfg, err := parseConfig(append(append([]string{}, base...), "-web-listen", ":443", "-web-acme", "auto"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WebACME != "203-0-113-10.sslip.io" || cfg.WebACMECache != filepath.Join(filepath.Dir(identity), "kkdesk-web-acme") {
		t.Fatalf("unexpected ACME defaults: %+v", cfg)
	}
	if cfg.Listen != ":8443" || cfg.webEnabled() {
		t.Fatalf("web options changed the IP entry: %+v", cfg)
	}
	for _, args := range [][]string{
		{"-web-listen", ":443"},
		{"-web-acme", "auto"},
		{"-web-acme-cache", "/tmp/web-cache"},
		{"-web-listen", ":443", "-web-acme", "https://desk.example.com"},
		{"-web-listen", "443", "-web-acme", "auto"},
		{"-web-listen", ":8443", "-web-acme", "auto"},
		{"-web-listen", ":443", "-web-tls-cert", "cert.pem"},
		{"-web-listen", ":443", "-web-tls-cert", "cert.pem", "-web-tls-key", "key.pem", "-web-acme", "auto"},
		{"-web-listen", ":443", "-web-acme", "auto", "-turn-public-ip", "::1"},
	} {
		if _, err := parseConfig(append(append([]string{}, base...), args...)); err == nil {
			t.Errorf("accepted invalid web flags: %v", args)
		}
	}
	for _, primary := range [][]string{nil, {"-acme", "desk.example.com"}, {"-tls-cert", "cert.pem", "-tls-key", "key.pem"}} {
		if _, err := parseConfig(append(primary, "-web-listen", ":8444", "-web-acme", "desk.example.com")); err == nil {
			t.Errorf("accepted separate web entry without IP mode: %v", primary)
		}
	}
}

func TestSeparateWebConfigJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	data := `{"tls-identity":"identity.pem","web-listen":":443","web-acme":"Desk.Example.com","web-acme-cache":"/web/cache"}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := parseConfig([]string{"-config", path, "-web-listen=:8444"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WebListen != ":8444" || cfg.WebACME != "desk.example.com" || cfg.WebACMECache != "/web/cache" {
		t.Fatalf("unexpected web configuration: %+v", cfg)
	}
}
