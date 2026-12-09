package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/tangoui/godesk/internal/core/config"
	"github.com/tangoui/godesk/internal/core/input"
	"github.com/tangoui/godesk/internal/core/pairing"
	"github.com/tangoui/godesk/internal/core/rendezvous"
	"github.com/tangoui/godesk/internal/core/session"
)

//go:embed testdata/web-test-frame.h264
var webTestFrame []byte

type webTestClipboard struct {
	mu    sync.Mutex
	value string
	path  string
}

func (c *webTestClipboard) ReadText() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.value, nil
}

func (c *webTestClipboard) WriteText(value string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.value = value
	return os.WriteFile(c.path, []byte(value), 0600)
}

// TestWebE2EHost is launched in its own process by Playwright. It exercises
// production host signaling, local admission, clipboard and file handling.
// The fixture generates video from one synthetic IDR and records input.
func TestWebE2EHost(t *testing.T) {
	dir := os.Getenv("GODESK_WEB_E2E_DIR")
	if dir == "" {
		t.Skip("started by the browser integration tests")
	}
	ca, err := os.ReadFile(os.Getenv("GODESK_WEB_E2E_CA"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("invalid test CA")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	previous := http.DefaultTransport
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = previous }()
	id, err := pairing.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	inputLog, err := os.Create(filepath.Join(dir, "input.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer inputLog.Close()
	results := json.NewEncoder(inputLog)
	board := &webTestClipboard{path: filepath.Join(dir, "clipboard-received.txt")}
	host := NewHost(HostConfig{
		Pairing: id, Addr: "127.0.0.1:0", WebLANAddr: "0.0.0.0:0", Password: "123456",
		// Browser connections follow the confirm setting; the browser tests
		// accept and reject requests through the files written below.
		Rotate: config.RotateNever, Clipboard: board,
		Remote: rendezvous.Config{
			URL: os.Getenv("GODESK_WEB_E2E_SERVER"), Token: os.Getenv("GODESK_SERVER_TOKEN"),
		},
		streamDesktop: func(p *session.Peer, _ context.Context) error {
			_ = p.SendAccessibility(true)
			_ = p.SendCursor(session.CursorPointer)
			_ = p.SendLockScreen(session.LockScreenUnlocked)
			_ = p.SendClipboard("来自被控端 · GoDesk")
			p.OnInput(func(event input.Event) { _ = results.Encode(event) })
			defer p.OnInput(nil)
			ticker := time.NewTicker(time.Second / 20)
			defer ticker.Stop()
			for {
				select {
				case <-p.Done():
					return nil
				case at := <-ticker.C:
					if err := p.WriteVideo(webTestFrame, at, true); err != nil {
						return err
					}
				}
			}
		},
	}, nil)
	defer host.Close()
	if err := host.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	pending := uint64(0)
	for t.Context().Err() == nil {
		st := host.State()
		if len(st.WebLANAddresses) != 0 && st.RemoteCode != "" {
			data, _ := json.Marshal(map[string]string{"lan": st.WebLANAddresses[0], "code": st.RemoteCode})
			if err := os.WriteFile(filepath.Join(dir, "ready.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			break
		}
		if st.WebLANError != "" || st.RemoteErr != "" {
			t.Fatalf("startup state: LAN=%s remote=%s", st.WebLANError, st.RemoteErr)
		}
		time.Sleep(25 * time.Millisecond)
	}
	decision := filepath.Join(dir, "decision")
	for t.Context().Err() == nil {
		st := host.State()
		if st.Phase == HostPending && st.Request != pending {
			pending = st.Request
			if err := os.WriteFile(filepath.Join(dir, "pending"), []byte(st.Peer), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if st.Phase == HostPending {
			if value, err := os.ReadFile(decision); err == nil {
				_ = os.Remove(decision)
				if string(value) == "reject" {
					host.RejectRequest(st.Request)
				} else {
					host.AcceptRequest(st.Request)
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
}
