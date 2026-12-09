package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestWebLANListenerLifecycle(t *testing.T) {
	host := NewHost(HostConfig{
		Addr: "127.0.0.1:0", WebLANAddr: "127.0.0.1:0",
		Pairing: testHostIdentity(t), Password: "123456",
	}, nil)
	defer host.Close()
	if len(host.State().WebLANAddresses) != 0 {
		t.Fatal("web listener advertised while the host is off")
	}
	if err := host.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	state := host.State()
	if len(state.WebLANAddresses) != 1 || state.WebLANError != "" {
		t.Fatalf("web listener not started: %+v", state)
	}
	addr := strings.TrimSuffix(state.WebLANAddresses[0], "/")
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	httpClient := &http.Client{Timeout: 2 * time.Second}
	res, err := httpClient.Get(addr + "/app-config.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]bool
	err = json.NewDecoder(res.Body).Decode(&cfg)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || err != nil || !cfg["lan"] {
		t.Fatalf("web config = %v, %v, %v", cfg, res.StatusCode, err)
	}
	endpoint := "ws" + strings.TrimPrefix(addr, "http") + "/v1/lan"
	_, denied, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"http://other.example"}},
	})
	if err == nil || denied == nil || denied.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin accepted: %v %v", denied, err)
	}
	conn, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {addr}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	var hello struct {
		Version int
		HostKey string
	}
	if err := wsjson.Read(ctx, conn, &hello); err != nil || hello.Version != 2 || hello.HostKey != host.cfg.Pairing.PublicKey() {
		t.Fatalf("LAN greeting = %+v, %v", hello, err)
	}
	host.SetWebLAN(false)
	if len(host.State().WebLANAddresses) != 0 || host.ListenAddr() == "" {
		t.Fatal("disabling the web listener should leave the native listener online")
	}
	if _, _, err := conn.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("disabling the listener should close pending signaling: %v", err)
	}
	if res, err := httpClient.Get(addr); err == nil {
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		t.Fatal("disabled web listener still served requests")
	}
}
