package relay

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func reservePipe(t *testing.T, l *boundedListener, ip netip.Addr) (*countedConn, net.Conn) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	return l.reserve(ip, a), b
}

func TestHandshakePermitsAreBoundedAndReturned(t *testing.T) {
	var l boundedListener
	fresh := netip.MustParseAddr("2001:db8::1")
	enrolled, live := reservePipe(t, &l, fresh)
	if !enrolled.release() {
		t.Fatal("promotion failed")
	}
	var sockets []*countedConn
	var oldest net.Conn
	for i := range maxPending / maxPerSource {
		ip := netip.MustParseAddr(fmt.Sprintf("192.0.2.%d", i+1))
		for range maxPerSource {
			c, other := reservePipe(t, &l, ip)
			if c == nil {
				t.Fatal("another source lost its handshake allowance")
			}
			if oldest == nil {
				oldest = other
			}
			sockets = append(sockets, c)
		}
	}
	c, _ := reservePipe(t, &l, fresh)
	if c == nil || len(l.pending) != maxPending || sockets[0].release() || !c.release() {
		t.Fatal("a full handshake pool must admit new sources without reviving a displaced socket")
	}
	if err := oldest.SetDeadline(time.Time{}); err == nil {
		t.Fatal("displaced socket still open")
	}
	check(t, live.SetDeadline(time.Time{}))
	for _, pending := range sockets {
		check(t, pending.Close())
		pending.release()
	}
	if len(l.pending) != 0 || len(l.sources) != 0 {
		t.Fatal("permits or source entries leaked")
	}
}

func TestSharedSourceCanRenewDespiteFullHandshakeAllowance(t *testing.T) {
	for _, addresses := range [][2]string{
		{"192.0.2.1", "::ffff:192.0.2.1"},
		{"2001:db8::1", "2001:db8::2"},
	} {
		t.Run(addresses[0], func(t *testing.T) {
			var l boundedListener
			ip, other := netip.MustParseAddr(addresses[0]), netip.MustParseAddr(addresses[1])
			enrolled, live := reservePipe(t, &l, ip)
			if !enrolled.release() {
				t.Fatal("enrollment failed")
			}
			active, negotiating := reservePipe(t, &l, ip)
			_, err := noteHello(&tls.ClientHelloInfo{Conn: active})
			check(t, err)
			idle, dropped := reservePipe(t, &l, ip)
			for i := 2; i < maxPerSource; i++ {
				reservePipe(t, &l, ip)
			}
			fresh, _ := reservePipe(t, &l, other)
			if fresh == nil || len(l.pending) != maxPerSource || len(l.sources) != 1 ||
				idle.release() || dropped.SetDeadline(time.Time{}) == nil {
				t.Fatal("shared source did not reclaim an idle handshake")
			}
			check(t, live.SetDeadline(time.Time{}))
			check(t, negotiating.SetDeadline(time.Time{}))
			if !fresh.release() || !active.release() {
				t.Fatal("live handshakes failed to promote")
			}
		})
	}
}

func TestNegotiatingPeersAreNotDisplacedBySameSourceChurn(t *testing.T) {
	for _, addresses := range [][2]string{
		{"192.0.2.1", "::ffff:192.0.2.1"},
		{"2001:db8::1", "2001:db8::2"},
	} {
		t.Run(addresses[0], func(t *testing.T) {
			var l boundedListener
			ip, other := netip.MustParseAddr(addresses[0]), netip.MustParseAddr(addresses[1])
			var conns []*countedConn
			var peers []net.Conn
			for range maxPerSource {
				conn, peer := reservePipe(t, &l, ip)
				if conn == nil {
					t.Fatal("initial allowance denied")
				}
				_, err := noteHello(&tls.ClientHelloInfo{Conn: conn})
				check(t, err)
				conns = append(conns, conn)
				peers = append(peers, peer)
			}
			for range 2 * maxPerSource {
				if conn, _ := reservePipe(t, &l, other); conn != nil {
					t.Fatal("same-source churn was admitted above the cap")
				}
			}
			if len(l.pending) != maxPerSource || len(l.sources) != 1 {
				t.Fatal("pending allowance grew")
			}
			for _, peer := range peers {
				check(t, peer.SetDeadline(time.Time{}))
			}
			if !conns[0].release() {
				t.Fatal("oldest persistent negotiation lost its permit")
			}
			if conn, _ := reservePipe(t, &l, other); conn == nil {
				t.Fatal("released permit was not reusable")
			}
		})
	}
}

func TestGlobalNegotiatingPoolRejectsNewSourcesWithoutEviction(t *testing.T) {
	var l boundedListener
	var first *countedConn
	for i := range maxPending / maxPerSource {
		ip := netip.MustParseAddr(fmt.Sprintf("192.0.2.%d", i+1))
		for range maxPerSource {
			conn, _ := reservePipe(t, &l, ip)
			if conn == nil {
				t.Fatal("initial allowance denied")
			}
			if first == nil {
				first = conn
			}
			_, err := noteHello(&tls.ClientHelloInfo{Conn: conn})
			check(t, err)
		}
	}
	if conn, _ := reservePipe(t, &l, netip.MustParseAddr("203.0.113.1")); conn != nil {
		t.Fatal("full negotiating pool admitted new peer")
	}
	if len(l.pending) != maxPending || !first.release() {
		t.Fatal("full pool evicted a negotiation")
	}
	if conn, _ := reservePipe(t, &l, netip.MustParseAddr("203.0.113.1")); conn == nil {
		t.Fatal("returned global permit not reusable")
	}
}

func TestEnrollmentPromotesOnlyToAssignedRole(t *testing.T) {
	f := newFixture(t)
	leaf := f.clients[1].outer.Certificates[0].Leaf
	key := sha256.Sum256(leaf.Raw)
	members, err := enroll([]tenant{{"test", strings.Repeat("a", 64), []string{fmt.Sprintf("%x", key)}}})
	check(t, err)
	b := broker{t.Context(), members, time.Now().Add(time.Minute)}
	runner := members[key]
	var center *member
	for _, m := range members {
		if m.role == centerRole {
			center = m
		}
	}
	for range cap(center.roleSlots) {
		center.roleSlots <- struct{}{}
	}
	var l boundedListener
	test := func(role string, want bool) {
		c, _ := reservePipe(t, &l, netip.MustParseAddr("192.0.2.1"))
		ctx, cancel := context.WithCancel(handshakeContext(t.Context(), tls.Server(c, &tls.Config{})))
		cancel() // Do not wait for a matching peer.
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, route+role, nil)
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Sec-WebSocket-Protocol", protocol)
		req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{leaf}}}
		b.ServeHTTP(httptest.NewRecorder(), req)
		if (len(l.pending) == 0) != want {
			t.Fatalf("unexpected handshake release on %s", role)
		}
		check(t, c.Close())
		if len(l.pending) != 0 || len(runner.slots) != 0 || len(center.roleSlots) != cap(center.roleSlots) {
			t.Fatal("slot ownership changed")
		}
	}
	test(centerRole, false)
	test(runnerRole, true)
	if len(runner.roleSlots) != 0 {
		t.Fatal("canceled request retained a role slot")
	}
	for range cap(runner.roleSlots) {
		runner.roleSlots <- struct{}{}
	}
	test(runnerRole, false)
}
