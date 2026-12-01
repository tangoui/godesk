package session

import "github.com/tangoui/kkdesk/internal/rendezvous"

func (p *Peer) WebClient() rendezvous.WebClient { return p.webClient }

// Web viewers distinguish a correct password from the local decision. This
// optional notification is sent only on sessions signaled as web connections.
func (p *Peer) SendWebAccepted() error {
	return p.sendMeta([]byte{0x57})
}
