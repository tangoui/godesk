package rendezvous

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"

	"github.com/tangoui/godesk/internal/core/pairing"
)

func TestWebSignaling(t *testing.T) {
	const token = "private-test-access-token-of-sufficient-length"
	const webToken = "separate-web-password"
	opts := DefaultServerOptions()
	opts.WebGuestTURNURLs = []string{"turn:127.0.0.1:3478?transport=tcp", "turns:localhost:5349?transport=tcp"}
	broker, err := NewServerWithOptions(token, "test-turn-secret-with-sufficient-entropy",
		[]string{"turn:127.0.0.1:3478"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/v1/web", broker.WebSignaling(webToken))
	mux.Handle("/", broker)
	native := httptest.NewServer(broker)
	defer native.Close()
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	endpoint := "wss" + strings.TrimPrefix(server.URL, "https") + "/v1/web"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	connect := func(origin string) (*websocket.Conn, *http.Response, error) {
		header := http.Header{"Origin": []string{origin}, "X-Forwarded-For": []string{"1.2.3.4"}}
		return websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: server.Client(), HTTPHeader: header})
	}
	if c, res, err := connect("https://invalid.example"); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		if c != nil {
			c.CloseNow()
		}
		t.Fatalf("foreign origin: %v, %v", res, err)
	}
	dial := func(code, password string) (*websocket.Conn, message, error) {
		t.Helper()
		c, _, err := connect(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		err = write(ctx, c, message{Type: "web_join", Code: code, WebToken: password})
		if err != nil {
			t.Fatal(err)
		}
		msg, err := read(ctx, c)
		return c, msg, err
	}

	cfg := Config{URL: native.URL, Token: token}
	legacyCode := NewCode()
	legacy, err := Register(ctx, cfg, legacyCode)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.CloseNow()
	identity, err := pairing.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	host, err := RegisterIdentityWithWeb(ctx, cfg, identity, true)
	if err != nil {
		t.Fatal(err)
	}
	defer host.CloseNow()
	for _, tc := range []struct{ code, password, want string }{
		{identity.DeviceCode(), token, "网页访问口令不正确"},
		{NewCode(), webToken, "被控设备未上线"},
		{legacyCode, webToken, "对方未开启网页版连接"},
	} {
		conn, _, err := dial(tc.code, tc.password)
		conn.CloseNow()
		if err == nil || err.Error() != tc.want {
			t.Fatalf("web join returned %v, want %q", err, tc.want)
		}
	}
	c, msg, err := dial(identity.DeviceCode(), webToken)
	if err != nil || msg.Type != "ready" || len(msg.ICE) != 1 || len(msg.ICE[0].URLs) != 3 {
		t.Fatalf("web ready: %+v, %v", msg, err)
	}
	if err := write(ctx, c, message{Type: "offer", Mode: "desktop", SDP: &webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: "test"}, Browser: "Chrome", OS: "macOS"}); err != nil {
		t.Fatal(err)
	}
	offer, err := ReadOffer(ctx, host)
	if err != nil || offer.Client != (WebClient{Browser: "Chrome", OS: "macOS"}) {
		t.Fatalf("forwarded offer: %+v, %v", offer, err)
	}
	if err := Reply(ctx, host, offer.ID, &webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: "test"}, ""); err != nil {
		t.Fatal(err)
	}
	if answer, err := read(ctx, c); err != nil || answer.Type != "answer" {
		t.Fatalf("web answer: %+v, %v", answer, err)
	}

	guest, err := Join(ctx, cfg, legacyCode)
	if err != nil {
		t.Fatalf("legacy desktop join: %v", err)
	}
	defer guest.Close()
}

func TestWebRateLimit(t *testing.T) {
	var limit webLimiter
	now := time.Unix(1234, 0)
	one := limit.acquire("127.0.0.1", now)
	two := limit.acquire("127.0.0.1", now)
	if one == nil || two == nil || limit.acquire("127.0.0.1", now) != nil {
		t.Fatal("per-IP concurrent limit")
	}
	two()
	one()
	for i := 2; i < webAttemptsPerMinute; i++ {
		release := limit.acquire("127.0.0.1", now)
		if release == nil {
			t.Fatalf("attempt %d unexpectedly denied", i+1)
		}
		release()
	}
	if limit.acquire("127.0.0.1", now) != nil {
		t.Fatal("fixed window budget did not apply")
	}
	for ip, time := range map[string]time.Time{"127.0.0.2": now, "127.0.0.1": now.Add(time.Minute)} {
		release := limit.acquire(ip, time)
		if release == nil {
			t.Fatalf("%s was blocked after its window or by another IP", ip)
		}
		release()
	}
}
