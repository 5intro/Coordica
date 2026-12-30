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

func TestHandshakePermitsAreBoundedAndReturned(t *testing.T) {
	var l boundedListener
	var releases []func()
	for i := range maxPending / maxPerSource {
		ip := netip.MustParseAddr(fmt.Sprintf("192.0.2.%d", i+1))
		for range maxPerSource {
			release := l.reserve(ip)
			if release == nil {
				t.Fatal("another source lost its handshake allowance")
			}
			releases = append(releases, release)
		}
		if l.reserve(netip.AddrFrom16(ip.As16())) != nil {
			t.Fatal("mapped source exceeded its allowance")
		}
	}
	if l.reserve(netip.MustParseAddr("2001:db8::1")) != nil {
		t.Fatal("exceeded shared handshake pool")
	}
	for _, release := range releases {
		release()
		release()
	}
	if l.pending != 0 || len(l.sources) != 0 {
		t.Fatal("permits or source entries leaked")
	}
	for range maxPerSource {
		if l.reserve(netip.MustParseAddr("2001:db8::1")) == nil {
			t.Fatal("IPv6 handshake denied")
		}
	}
	if l.reserve(netip.MustParseAddr("2001:db8::2")) != nil {
		t.Fatal("IPv6 subnet exceeded its allowance")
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
		release := l.reserve(netip.MustParseAddr("192.0.2.1"))
		a, other := net.Pipe()
		defer other.Close()
		c := &countedConn{a, release}
		ctx, cancel := context.WithCancel(handshakeContext(t.Context(), tls.Server(c, &tls.Config{})))
		cancel() // Do not wait for a matching peer.
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, route+role, nil)
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Sec-WebSocket-Protocol", protocol)
		req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{leaf}}}
		b.ServeHTTP(httptest.NewRecorder(), req)
		if (l.pending == 0) != want {
			t.Fatalf("unexpected handshake release on %s", role)
		}
		check(t, c.Close())
		if l.pending != 0 || len(runner.slots) != 0 || len(center.roleSlots) != cap(center.roleSlots) {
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
