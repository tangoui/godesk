package session

import (
	"context"
	"encoding/binary"
	"net"
	"runtime"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/tangoui/godesk/internal/core/rendezvous"
)

func (p *Peer) WebClient() rendezvous.WebClient { return p.webClient }

// Web viewers distinguish a correct password from the local decision. This
// optional notification is sent only on sessions signaled as web connections.
func (p *Peer) SendWebAccepted() error {
	return p.sendMeta(append([]byte{0x57}, runtime.GOOS...))
}

// HandshakeWeb bridges the LAN v2 JSON greeting and SDP exchange to individual
// WebSocket messages. The adapter supplies the real HTTP peer address and
// always marks the connection as a browser request.
func (h *Host) HandshakeWeb(ctx context.Context, conn *websocket.Conn, remote net.Addr) (*Peer, error) {
	defer conn.CloseNow()
	conn.SetReadLimit(maxSignalMsg)
	first, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := wsjson.Write(first, conn, sigMsg{Version: lanVersion, HostKey: h.identity.PublicKey()}); err != nil {
		return nil, err
	}
	var offer sigMsg
	if err := wsjson.Read(first, conn, &offer); err != nil {
		return nil, err
	}
	cancel()
	if offer.Mobile != nil || offer.Mode != ModeDesktop && offer.Mode != ModeFiles {
		return nil, ErrHostSignature
	}
	auth, stop := context.WithTimeout(ctx, signalTimeout)
	defer stop()
	return h.answerLAN(auth, offer, remote, rendezvous.NewWebClient(offer.Browser, offer.OS), func(answer sigMsg) error {
		err := wsjson.Write(auth, conn, answer)
		_ = conn.CloseNow()
		return err
	})
}

// OnWebClipboard receives clipboard text with its wire ID for the optional
// browser acknowledgement.
func (p *Peer) OnWebClipboard(receive func(uint32, string)) {
	p.mu.Lock()
	p.onWebClipboard = receive
	p.mu.Unlock()
}

func (p *Peer) SendWebClipboardResult(id uint32, applied bool) error {
	result := byte(0)
	if applied {
		result = 1
	}
	return p.sendMeta(binary.BigEndian.AppendUint32([]byte{0x56, result}, id))
}
