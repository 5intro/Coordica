package relay

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"slices"
	"sync"
)

// The socket address comes from Accept, never from proxy headers. Hold a
// separate permit through TLS and the first HTTP request (keep-alive is off).
type boundedListener struct {
	net.Listener
	mu      sync.Mutex
	pending []*countedConn // oldest first, never includes promoted sockets
	sources map[netip.Addr]int
}

const (
	maxPending = 96
	// Two independent Center/Runner pairs may start simultaneously behind one NAT.
	maxPerSource = 2 * (centerSlots + runnerSlots)
)

func (l *boundedListener) reserve(ip netip.Addr, socket net.Conn) *countedConn {
	ip = ip.Unmap()
	if ip.Is6() {
		ip = netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	l.mu.Lock()
	if !ip.IsValid() {
		l.mu.Unlock()
		return nil
	}
	if l.sources == nil {
		l.sources = make(map[netip.Addr]int)
	}
	var displaced *countedConn
	if l.sources[ip] >= maxPerSource || len(l.pending) >= maxPending {
		displaced = l.victim(ip)
		if displaced == nil {
			// Never let an unauthenticated arrival evict a TLS negotiation.
			// Completed/deadline-expired handshakes return their permits.
			l.mu.Unlock()
			return nil
		}
		l.remove(displaced)
	}
	c := &countedConn{Conn: socket, pool: l, ip: ip}
	l.pending = append(l.pending, c)
	l.sources[ip]++
	l.mu.Unlock()
	if displaced != nil {
		// A displaced socket can no longer promote, even if its final
		// handshake bytes arrived while the new permit was being assigned.
		_ = displaced.Conn.Close()
	}
	return c
}

// Under pressure reclaim only an idle pre-TLS socket. At the source limit
// that socket must belong to the same normalized source; at the global limit
// prefer a larger source's idle slot. An in-progress negotiation has a finite
// handshake deadline and is never displaced by a new unauthenticated peer.
// This bounds same-source churn without pretending a shared-source flood is
// entirely preventable before authentication. Called under l.mu.
func (l *boundedListener) victim(ip netip.Addr) *countedConn {
	var oldest *countedConn
	own := l.sources[ip]
	for _, p := range l.pending {
		if p.negotiating {
			continue
		}
		if own >= maxPerSource {
			if p.ip == ip {
				return p
			}
			continue
		}
		share := l.sources[p.ip]
		if p.ip != ip && share <= own {
			continue
		}
		if oldest == nil || share > l.sources[oldest.ip] {
			oldest = p
		}
	}
	return oldest
}

// A ClientHello is a scheduling hint only. mTLS and the registered leaf
// still have to be verified before the broker can take an active slot.
func noteHello(hello *tls.ClientHelloInfo) (*tls.Config, error) {
	c := hello.Conn.(*countedConn)
	c.pool.mu.Lock()
	c.negotiating = true
	c.pool.mu.Unlock()
	return nil, nil
}

// Called under l.mu. Promotion, displacement and Close race for a single
// permit. Only the first removes it, so late closes cannot affect new peers.
func (l *boundedListener) remove(c *countedConn) bool {
	i := slices.Index(l.pending, c)
	if i < 0 {
		return false
	}
	l.pending = slices.Delete(l.pending, i, i+1)
	l.sources[c.ip]--
	if l.sources[c.ip] == 0 {
		delete(l.sources, c.ip)
	}
	return true
}

func (l *boundedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if addr, ok := c.RemoteAddr().(*net.TCPAddr); ok {
			if pending := l.reserve(addr.AddrPort().Addr(), c); pending != nil {
				return pending, nil
			}
		}
		_ = c.Close()
	}
}

type countedConn struct {
	net.Conn
	pool        *boundedListener
	ip          netip.Addr
	negotiating bool // guarded by pool.mu
}

func (c *countedConn) release() bool {
	c.pool.mu.Lock()
	defer c.pool.mu.Unlock()
	return c.pool.remove(c)
}

func (c *countedConn) Close() error {
	c.release()
	return c.Conn.Close()
}

type handshakeKey struct{}

func handshakeContext(ctx context.Context, c net.Conn) context.Context {
	// net/http needs the *tls.Conn unwrapped to populate Request.TLS.
	return context.WithValue(ctx, handshakeKey{}, c.(*tls.Conn).NetConn().(*countedConn))
}
