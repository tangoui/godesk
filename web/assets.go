// Package web serves the browser controller bundled by Vite.
package web

import (
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed all:dist
var bundle embed.FS

type Config struct {
	LAN      bool `json:"lan"`
	WebToken bool `json:"webToken"`
}

func Handler(config Config) http.Handler {
	dist, err := fs.Sub(bundle, "dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme := "wss"
		if config.LAN {
			scheme = "ws"
		}
		connect := "'self'"
		if r.Host != "" && strings.IndexFunc(r.Host, func(ch rune) bool {
			return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-:[]", ch)
		}) == -1 {
			connect += " " + scheme + "://" + r.Host
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; media-src 'self' blob:; connect-src "+connect+"; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/app-config.json" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(config)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/")
		if r.URL.Path == "/" {
			path = "index.html"
		} else if !strings.HasPrefix(path, "assets/") || !fs.ValidPath(path) ||
			strings.HasSuffix(path, ".br") || strings.HasSuffix(path, ".gz") {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(path, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		w.Header().Add("Vary", "Accept-Encoding")
		encoding := preferredEncoding(r.Header.Values("Accept-Encoding"))
		if encoding == "" {
			http.Error(w, "no acceptable content encoding", http.StatusNotAcceptable)
			return
		}
		if encoding != "identity" {
			extension := encoding
			if encoding == "gzip" {
				extension = "gz"
			}
			if file, err := dist.Open(path + "." + extension); err == nil {
				defer file.Close()
				info, err := file.Stat()
				if err != nil {
					http.Error(w, "cannot read asset", http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Encoding", encoding)
				w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
				http.ServeContent(w, r, path, time.Time{}, file.(io.ReadSeeker))
				return
			}
		}
		files.ServeHTTP(w, r)
	})
}

func preferredEncoding(values []string) string {
	quality := map[string]float64{}
	for _, value := range values {
		for entry := range strings.SplitSeq(value, ",") {
			name, parameter, _ := strings.Cut(entry, ";")
			name = strings.ToLower(strings.TrimSpace(name))
			q := 1.0
			if parameter != "" {
				key, raw, _ := strings.Cut(strings.TrimSpace(parameter), "=")
				var err error
				q, err = strconv.ParseFloat(strings.TrimSpace(raw), 64)
				if key != "q" || err != nil || !(q >= 0 && q <= 1) {
					q = 0
				}
			}
			quality[name] = q
		}
	}
	best, bestQuality := "", 0.0
	for _, encoding := range []string{"br", "gzip", "identity"} {
		q, explicit := quality[encoding]
		if !explicit {
			q = quality["*"]
			if encoding == "identity" && q == 0 {
				if _, wildcard := quality["*"]; !wildcard {
					q = 0.001 // Implicit identity is the fallback.
				}
			}
		}
		if q > bestQuality {
			best, bestQuality = encoding, q
		}
	}
	return best
}
