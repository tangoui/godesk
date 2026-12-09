package rendezvous

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// WebClient identifies the source of a browser offer for the local approval UI.
// Browser and OS are self-reported labels, not credentials.
type WebClient struct {
	Browser string
	OS      string
}

func (c WebClient) IsWeb() bool { return c.Browser != "" }

func (c WebClient) Label() string {
	return "网页版 · " + c.Browser + " · " + c.OS
}

func NewWebClient(browser, os string) WebClient {
	switch browser {
	case "Chrome", "Edge", "Safari", "Firefox", "Chromium":
	default:
		browser = "其他浏览器"
	}
	switch os {
	case "macOS", "Windows", "Linux", "iOS", "Android", "ChromeOS":
	default:
		os = "其他系统"
	}
	return WebClient{Browser: browser, OS: os}
}

const (
	webAttemptsPerMinute = 12
	webConcurrentPerIP   = 2
	maxWebSources        = 8192
)

type webLimitEntry struct {
	since    time.Time
	attempts int
	active   int
}

type webLimiter struct {
	mu      sync.Mutex
	sources map[string]*webLimitEntry
	swept   time.Time
}

func (l *webLimiter) acquire(ip string, now time.Time) func() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sources == nil {
		l.sources = make(map[string]*webLimitEntry)
	}
	if now.Sub(l.swept) >= time.Minute {
		for ip, entry := range l.sources {
			if entry.active == 0 && now.Sub(entry.since) >= time.Minute {
				delete(l.sources, ip)
			}
		}
		l.swept = now
	}
	entry := l.sources[ip]
	if entry == nil {
		if len(l.sources) >= maxWebSources {
			return nil
		}
		entry = &webLimitEntry{since: now}
		l.sources[ip] = entry
	}
	if now.Sub(entry.since) >= time.Minute {
		entry.since, entry.attempts = now, 0
	}
	if entry.active >= webConcurrentPerIP || entry.attempts >= webAttemptsPerMinute {
		return nil
	}
	entry.active++
	entry.attempts++
	return func() {
		l.mu.Lock()
		entry.active--
		l.mu.Unlock()
	}
}

func logWebFailure(ip, reason string) {
	log.Printf("godesk web join from %s: %s", ip, reason)
}

// WebSignaling serves browser joins independently of the authenticated device
// endpoint. Only signed desktop registrations can opt in.
func (s *Server) WebSignaling(token string) http.Handler {
	expected := sha256.Sum256([]byte(token))
	var limit webLimiter
	var limited atomic.Uint64
	slots := make(chan struct{}, min(128, cap(s.slots)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || !strings.EqualFold(r.Header.Get("Origin"), "https://"+r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			http.Error(w, "invalid remote address", http.StatusBadRequest)
			return
		}
		if addr, err := netip.ParseAddr(ip); err == nil {
			ip = addr.Unmap().WithZone("").String()
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "server busy", http.StatusServiceUnavailable)
			return
		}
		release := limit.acquire(ip, time.Now())
		if release == nil {
			if count := limited.Add(1); count == 1 || count%100 == 0 {
				log.Printf("godesk web join: %d requests rate limited", count)
			}
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		defer release()
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(readLimit)
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		join, err := read(ctx, conn)
		cancel()
		if err != nil {
			return
		}
		if join.Type != "web_join" || !IsCode(join.Code) {
			logWebFailure(ip, "invalid join")
			sendError(r.Context(), conn, "设备码格式不正确")
			return
		}
		presented := sha256.Sum256([]byte(join.WebToken))
		if token != "" && subtle.ConstantTimeCompare(expected[:], presented[:]) != 1 {
			logWebFailure(ip, "incorrect web token")
			sendError(r.Context(), conn, "网页访问口令不正确")
			return
		}
		s.join(r.Context(), conn, NormalizeCode(join.Code), ip)
	})
}
