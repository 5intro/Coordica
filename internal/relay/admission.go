package relay

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"sync"
)

// The socket address comes from Accept, never from proxy headers. Hold a
// separate permit through TLS and the first HTTP request (keep-alive is off).
type boundedListener struct {
	net.Listener
	mu      sync.Mutex
	pending int
	sources map[netip.Addr]int
}

const (
	maxPending   = 96
	maxPerSource = 16
)

func (l *boundedListener) reserve(ip netip.Addr) func() {
	ip = ip.Unmap()
	if ip.Is6() {
		ip = netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !ip.IsValid() || l.pending >= maxPending || l.sources[ip] >= maxPerSource {
		return nil
	}
	if l.sources == nil {
		l.sources = make(map[netip.Addr]int)
	}
	l.pending++
	l.sources[ip]++
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.pending--
		l.sources[ip]--
		if l.sources[ip] == 0 {
			delete(l.sources, ip)
		}
	})
}

func (l *boundedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if addr, ok := c.RemoteAddr().(*net.TCPAddr); ok {
			if release := l.reserve(addr.AddrPort().Addr()); release != nil {
				return &countedConn{c, release}, nil
			}
		}
		_ = c.Close()
	}
}

type countedConn struct {
	net.Conn
	release func()
}

func (c *countedConn) Close() error {
	defer c.release()
	return c.Conn.Close()
}

type handshakeKey struct{}

func handshakeContext(ctx context.Context, c net.Conn) context.Context {
	// net/http needs the *tls.Conn unwrapped to populate Request.TLS.
	return context.WithValue(ctx, handshakeKey{}, c.(*tls.Conn).NetConn().(*countedConn).release)
}
