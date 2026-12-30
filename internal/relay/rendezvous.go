package relay

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/coder/websocket"
)

type tenant struct {
	ID      string   `json:"id"`
	Center  string   `json:"center"`
	Runners []string `json:"runners"`
}

type member struct {
	role      string
	offers    chan *offer
	slots     chan struct{}
	roleSlots chan struct{}
}

// No tenant ID, destination or resource selector is accepted on the wire.
// Each pinned leaf belongs to exactly one role in one private rendezvous.
func enroll(tenants []tenant) (map[[32]byte]*member, error) {
	invalid := errors.New("invalid or duplicate relay tenant or certificate enrollment")
	if len(tenants) == 0 || len(tenants) > 16 {
		return nil, invalid
	}
	ids := make(map[string]bool)
	name := regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
	members := make(map[[32]byte]*member)
	centers, runners := make(chan struct{}, 128), make(chan struct{}, 160)
	for _, t := range tenants {
		if !name.MatchString(t.ID) || ids[t.ID] || len(t.Runners) == 0 || len(t.Runners) > 32 {
			return nil, invalid
		}
		ids[t.ID] = true
		offers := make(chan *offer)
		for i, pin := range append([]string{t.Center}, t.Runners...) {
			raw, err := hex.DecodeString(pin)
			if err != nil || len(raw) != sha256.Size || hex.EncodeToString(raw) != pin {
				return nil, invalid
			}
			key := [32]byte(raw)
			if members[key] != nil {
				return nil, invalid
			}
			role, capacity, pool := runnerRole, runnerSlots, runners
			if i == 0 {
				role, capacity, pool = centerRole, centerSlots, centers
			}
			members[key] = &member{role, offers, make(chan struct{}, capacity), pool}
		}
	}
	return members, nil
}

type broker struct {
	ctx     context.Context
	members map[[32]byte]*member
	expires time.Time
}

type offer struct {
	expiry    time.Time
	connected chan *websocket.Conn
	done      chan struct{}
}

func (b broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
		http.Error(w, "client certificate required", http.StatusForbidden)
		return
	}
	chain := r.TLS.VerifiedChains[0]
	leaf := chain[0]
	m := b.members[sha256.Sum256(leaf.Raw)]
	if m == nil || leaf.IsCA || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth ||
		r.Method != http.MethodGet || r.RequestURI != route+m.role || len(r.Header.Values("Origin")) != 0 ||
		r.Header.Get("Sec-WebSocket-Protocol") != protocol || r.ContentLength != 0 || r.Header.Get("Upgrade") != "websocket" {
		http.NotFound(w, r)
		return
	}
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	default:
		http.Error(w, "busy", http.StatusTooManyRequests)
		return
	}
	// Only a verified, enrolled peer on its assigned route can move from
	// the handshake pool into the dedicated capacity for its role.
	select {
	case m.roleSlots <- struct{}{}:
		defer func() { <-m.roleSlots }()
	default:
		http.Error(w, "busy", http.StatusTooManyRequests)
		return
	}
	if pending, ok := r.Context().Value(handshakeKey{}).(*countedConn); ok && !pending.release() {
		return
	}
	expiry := b.expires
	for _, c := range chain {
		if c.NotAfter.Before(expiry) {
			expiry = c.NotAfter
		}
	}
	if m.role == centerRole {
		b.center(w, r, m, expiry)
	} else {
		b.runner(w, r, m, expiry)
	}
}

func upgrade(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{protocol}})
	if err == nil {
		ws.SetReadLimit(maxFrame)
	}
	return ws, err
}

// Rendezvous before the HTTP upgrade. Canceled requests fall off the
// unbuffered channel and no unpaired payload is read or queued.
func (b broker) center(w http.ResponseWriter, r *http.Request, m *member, expiry time.Time) {
	slot := &offer{expiry, make(chan *websocket.Conn), make(chan struct{})}
	select {
	case m.offers <- slot:
	case <-r.Context().Done():
		return
	case <-time.After(min(20*time.Second, time.Until(expiry))):
		http.Error(w, "renew", http.StatusRequestTimeout)
		return
	}
	if !time.Now().Before(expiry) {
		close(slot.connected)
		http.Error(w, "expired", http.StatusForbidden)
		return
	}
	ws, err := upgrade(w, r)
	if err != nil {
		close(slot.connected)
		return
	}
	defer ws.CloseNow()
	select {
	case slot.connected <- ws:
		<-slot.done
	case <-slot.done:
	case <-b.ctx.Done():
	}
}

func (b broker) runner(w http.ResponseWriter, r *http.Request, m *member, expiry time.Time) {
	var slot *offer
	select {
	case slot = <-m.offers:
	case <-r.Context().Done():
		return
	case <-time.After(min(3*time.Second, time.Until(expiry))):
		http.Error(w, "peer unavailable", http.StatusServiceUnavailable)
		return
	}
	defer close(slot.done)
	until := min(lifetime, time.Until(expiry), time.Until(slot.expiry))
	if until <= 0 {
		http.Error(w, "expired", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, until)
	defer cancel()
	select {
	case center := <-slot.connected:
		if center == nil {
			http.Error(w, "peer unavailable", http.StatusServiceUnavailable)
			return
		}
		runner, err := upgrade(w, r)
		if err != nil {
			return
		}
		defer runner.CloseNow()
		ended := make(chan struct{})
		go func() {
			forward(ctx, center, runner)
			cancel()
			close(ended)
		}()
		forward(ctx, runner, center)
		cancel()
		<-ended
	case <-ctx.Done():
		http.Error(w, "peer unavailable", http.StatusServiceUnavailable)
	}
}

// One bounded encrypted message at a time per direction, with backpressure.
// The first message in each direction must start with a TLS handshake.
func forward(ctx context.Context, from, to *websocket.Conn) {
	const maxBytes = 256 << 20
	for sent := 0; sent < maxBytes; {
		kind, buf, err := from.Read(ctx)
		if err != nil || kind != websocket.MessageBinary || len(buf) == 0 || len(buf) > maxBytes-sent {
			return
		}
		if sent == 0 && (len(buf) < 5 || buf[0] != 22 || buf[1] != 3) {
			return
		}
		write, done := context.WithTimeout(ctx, 15*time.Second)
		err = to.Write(write, kind, buf)
		done()
		if err != nil {
			return
		}
		sent += len(buf)
	}
}
