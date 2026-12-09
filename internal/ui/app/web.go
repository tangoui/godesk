package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/tangoui/godesk/internal/core/session"
	"github.com/tangoui/godesk/web"
)

const DefaultWebLANAddr = ":21119"

type webLANState struct {
	server *http.Server
	cancel context.CancelFunc
	addr   *net.TCPAddr
	err    string
}

func (s webLANState) urls(local []string) []string {
	if s.addr == nil {
		return nil
	}
	port := strconv.Itoa(s.addr.Port)
	if !s.addr.IP.IsUnspecified() {
		return []string{"http://" + net.JoinHostPort(s.addr.IP.String(), port) + "/"}
	}
	urls := make([]string, 0, len(local))
	for _, host := range local {
		urls = append(urls, "http://"+net.JoinHostPort(host, port)+"/")
	}
	if len(urls) == 0 {
		urls = append(urls, "http://127.0.0.1:"+port+"/")
	}
	return urls
}

func (h *Host) SetWebLAN(on bool) {
	h.mu.Lock()
	defer h.notify()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if !on {
		h.cfg.WebLANAddr = ""
		h.stopWebLANLocked()
		return
	}
	h.cfg.WebLANAddr = DefaultWebLANAddr
	h.startWebLANLocked()
}

func (h *Host) startWebLANLocked() {
	if h.cfg.WebLANAddr == "" || h.ln == nil || h.webLAN.server != nil {
		return
	}
	ln, err := net.Listen("tcp4", h.cfg.WebLANAddr)
	if err != nil {
		h.webLAN.err = fmt.Sprintf("无法监听局域网网页入口 %s：%v", h.cfg.WebLANAddr, err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	mux := http.NewServeMux()
	mux.Handle("/", web.Handler(web.Config{LAN: true}))
	mux.Handle("/v1/lan", h.webLANSignaling(ctx, h.ln))
	server := &http.Server{
		Handler: mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	h.webLAN = webLANState{server: server, cancel: cancel, addr: ln.Addr().(*net.TCPAddr)}
	h.wg.Go(func() {
		if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("godesk LAN web: %v", err)
		}
	})
}

func (h *Host) stopWebLANLocked() {
	if h.webLAN.server != nil {
		h.webLAN.cancel()
		_ = h.webLAN.server.Close()
	}
	h.webLAN = webLANState{}
}

func (h *Host) webLANSignaling(ctx context.Context, host *session.Host) http.Handler {
	limit := newHandshakeLimiter(maxHandshakes, maxHandshakesPerIP)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Origin"), "http://"+r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		addr, err := net.ResolveTCPAddr("tcp", r.RemoteAddr)
		if err != nil || addr == nil {
			http.Error(w, "invalid remote address", http.StatusBadRequest)
			return
		}
		release, ok := limit.acquire(session.SourceKey(addr.IP.String()))
		if !ok {
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		h.mu.Lock()
		if h.closed || ctx.Err() != nil {
			h.mu.Unlock()
			release()
			http.Error(w, "host unavailable", http.StatusServiceUnavailable)
			return
		}
		h.wg.Add(1)
		h.mu.Unlock()
		defer h.wg.Done()
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			release()
			return
		}
		p, err := host.HandshakeWeb(ctx, conn, addr)
		release()
		if err == nil {
			h.handle(p, ctx, false, "", "")
		}
	})
}
