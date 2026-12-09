package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/idna"

	"github.com/tangoui/godesk/internal/core/rendezvous"
)

const defaultListen = "127.0.0.1:8080"

type serverConfig struct {
	ACME           string         `json:"acme"`
	ACMECache      string         `json:"acme-cache"`
	WebListen      string         `json:"web-listen"`
	WebACME        string         `json:"web-acme"`
	WebACMECache   string         `json:"web-acme-cache"`
	WebCert        string         `json:"web-tls-cert"`
	WebKey         string         `json:"web-tls-key"`
	WebToken       string         `json:"web-token"`
	Listen         string         `json:"listen"`
	Cert           string         `json:"tls-cert"`
	Key            string         `json:"tls-key"`
	Identity       string         `json:"tls-identity"`
	TURNListen     string         `json:"turn-listen"`
	TURNTCPListen  string         `json:"turn-tcp-listen"`
	TURNTLSListen  string         `json:"turn-tls-listen"`
	TURNHost       string         `json:"turn-host"`
	PublicIP       string         `json:"turn-public-ip"`
	RelayBind      string         `json:"relay-bind"`
	MinPort        int            `json:"relay-min"`
	MaxPort        int            `json:"relay-max"`
	RelayOnly      bool           `json:"relay-only"`
	MaxConnections int            `json:"max-signaling-connections"`
	CredentialTTL  configDuration `json:"turn-credential-ttl"`
}

func parseConfig(args []string) (serverConfig, error) {
	var cfg serverConfig
	var configPath string
	flags := flag.NewFlagSet("godesk-server", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	flags.StringVar(&configPath, "config", "", "optional JSON configuration file")
	flags.StringVar(&cfg.Listen, "listen", defaultListen, "signaling listen address")
	flags.StringVar(&cfg.ACME, "acme", "", "domain for automatic Let's Encrypt HTTPS (requires public TCP 443)")
	flags.StringVar(&cfg.ACMECache, "acme-cache", "godesk-acme", "directory used to persist ACME account keys and certificates")
	flags.StringVar(&cfg.WebListen, "web-listen", "", "separate browser HTTPS listen address in IP public-key mode")
	flags.StringVar(&cfg.WebACME, "web-acme", "", "Let's Encrypt domain for the web listener, or auto for the public IP's sslip.io name (requires public TCP 443)")
	flags.StringVar(&cfg.WebACMECache, "web-acme-cache", "", "web ACME cache directory (defaults to godesk-web-acme beside the TLS identity)")
	flags.StringVar(&cfg.WebCert, "web-tls-cert", "", "web listener TLS certificate PEM including chain")
	flags.StringVar(&cfg.WebKey, "web-tls-key", "", "web listener TLS private key PEM")
	flags.StringVar(&cfg.WebToken, "web-token", "", "optional password for browser connections (separate from the service token)")
	flags.StringVar(&cfg.Cert, "tls-cert", "", "TLS certificate PEM including chain")
	flags.StringVar(&cfg.Key, "tls-key", "", "TLS private key PEM")
	flags.StringVar(&cfg.Identity, "tls-identity", "", "persistent private key PEM for IP and public-key TLS")
	flags.StringVar(&cfg.TURNListen, "turn-listen", "0.0.0.0:3478", "TURN UDP listen address")
	flags.StringVar(&cfg.TURNTCPListen, "turn-tcp-listen", "", "TURN TCP listen address in IP public-key mode (defaults to -turn-listen)")
	flags.StringVar(&cfg.TURNTLSListen, "turn-tls-listen", "", "optional TURN TLS listen address")
	flags.StringVar(&cfg.TURNHost, "turn-host", "", "public DNS name used by TURN TLS")
	flags.StringVar(&cfg.PublicIP, "turn-public-ip", "", "public IPv4 advertised for TURN allocations")
	flags.StringVar(&cfg.RelayBind, "relay-bind", "0.0.0.0", "local IPv4 to bind relay allocations")
	flags.IntVar(&cfg.MinPort, "relay-min", 49160, "first UDP relay port")
	flags.IntVar(&cfg.MaxPort, "relay-max", 49259, "last UDP relay port")
	flags.BoolVar(&cfg.RelayOnly, "relay-only", false, "require media to use the relay")
	opts := rendezvous.DefaultServerOptions()
	flags.IntVar(&cfg.MaxConnections, "max-signaling-connections", opts.MaxConnections, "maximum simultaneous signaling connections")
	flags.TextVar(&cfg.CredentialTTL, "turn-credential-ttl", configDuration(opts.CredentialTTL), "TURN credential lifetime, for example 2h")
	if err := flags.Parse(args); err != nil {
		return cfg, err
	}
	if flags.NArg() != 0 {
		return cfg, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if configPath != "" {
		overrides := make(map[string]string)
		flags.Visit(func(f *flag.Flag) { overrides[f.Name] = f.Value.String() })
		if err := loadConfig(configPath, &cfg); err != nil {
			return cfg, err
		}
		for name, value := range overrides {
			if err := flags.Set(name, value); err != nil {
				return cfg, err
			}
		}
	}
	if cfg.MaxConnections < 1 {
		return cfg, errors.New("max-signaling-connections must be positive")
	}
	if time.Duration(cfg.CredentialTTL) < time.Second {
		return cfg, errors.New("turn-credential-ttl must be at least 1s")
	}
	if cfg.TURNTCPListen != "" && cfg.Identity == "" && !cfg.webEnabled() {
		return cfg, errors.New("turn-tcp-listen requires TLS")
	}
	if cfg.ACME != "" {
		if cfg.Identity != "" || cfg.Cert != "" || cfg.Key != "" {
			return cfg, errors.New("acme cannot be combined with tls-identity, tls-cert or tls-key")
		}
		if cfg.Listen == defaultListen {
			cfg.Listen = ":443"
		}
	}
	if err := cfg.configureWebListener(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (cfg serverConfig) webEnabled() bool {
	return cfg.Identity == "" && (cfg.ACME != "" || cfg.Cert != "" && cfg.Key != "")
}

func (cfg *serverConfig) configureWebListener() error {
	if cfg.WebListen == "" {
		if cfg.WebACME != "" || cfg.WebACMECache != "" || cfg.WebCert != "" || cfg.WebKey != "" {
			return errors.New("web certificate options require -web-listen")
		}
		return nil
	}
	if cfg.Identity == "" || cfg.ACME != "" || cfg.Cert != "" || cfg.Key != "" {
		return errors.New("web-listen requires -tls-identity; with -acme or -tls-cert use the main HTTPS entry for browsers")
	}
	_, port, err := net.SplitHostPort(cfg.WebListen)
	if err != nil || port == "" {
		return errors.New("web-listen must be a host:port address, for example :443")
	}
	if cfg.WebListen == cfg.Listen && tcpListenerPort(cfg.WebListen) != 0 {
		return errors.New("web-listen and listen must use separate TCP addresses")
	}
	if cfg.WebACME == "" {
		if cfg.WebCert == "" || cfg.WebKey == "" {
			return errors.New("web-listen requires -web-acme or both -web-tls-cert and -web-tls-key")
		}
		if cfg.WebACMECache != "" {
			return errors.New("web-acme-cache requires -web-acme")
		}
		return nil
	}
	if cfg.WebCert != "" || cfg.WebKey != "" {
		return errors.New("web-acme cannot be combined with web-tls-cert or web-tls-key")
	}
	if cfg.WebACME == "auto" {
		ip := net.ParseIP(cfg.PublicIP).To4()
		if ip == nil {
			return errors.New("web-acme auto requires an IPv4 address in -turn-public-ip")
		}
		cfg.WebACME = strings.ReplaceAll(ip.String(), ".", "-") + ".sslip.io"
	}
	host, err := idna.Lookup.ToASCII(strings.TrimSuffix(cfg.WebACME, "."))
	if err != nil || !strings.Contains(host, ".") || len(host) > 253 || net.ParseIP(host) != nil {
		return errors.New("web-acme requires a DNS hostname or auto")
	}
	cfg.WebACME = host
	if cfg.WebACMECache == "" {
		cfg.WebACMECache = filepath.Join(filepath.Dir(cfg.Identity), "godesk-web-acme")
	}
	return nil
}

func loadConfig(path string, cfg *serverConfig) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	dec := json.NewDecoder(file)
	dec.DisallowUnknownFields()
	target := cfg
	if err := dec.Decode(&target); err != nil {
		return fmt.Errorf("read config %q: %w", path, err)
	}
	if target == nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		return fmt.Errorf("config %q must contain one JSON object", path)
	}
	return nil
}

type configDuration time.Duration

func (d configDuration) MarshalText() ([]byte, error) {
	return []byte(time.Duration(d).String()), nil
}

func (d *configDuration) UnmarshalText(data []byte) error {
	value, err := time.ParseDuration(string(data))
	if err != nil {
		return err
	}
	*d = configDuration(value)
	return nil
}

func (d *configDuration) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	return d.UnmarshalText([]byte(value))
}
