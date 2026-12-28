package discovery

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/multiformats/go-multiaddr"
)

func testNetwork(t *testing.T) (string, string) {
	t.Helper()
	key := make([]byte, 32)
	serviceID := make([]byte, 4)
	if _, err := cryptorand.Read(key); err != nil {
		t.Fatal(err)
	}
	if _, err := cryptorand.Read(serviceID); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(key), "mortise-test-" + hex.EncodeToString(serviceID)
}

func testService(t *testing.T, psk, serviceName string, onJoined func(peer.ID)) *Service {
	t.Helper()
	s, err := NewService(psk, onJoined)
	if err != nil {
		t.Fatal(err)
	}
	s.serviceName = serviceName
	return s
}

func differentTestPSK(t *testing.T, psk string) string {
	t.Helper()
	key, err := hex.DecodeString(psk)
	if err != nil {
		t.Fatal(err)
	}
	key[0] ^= 1
	return hex.EncodeToString(key)
}
func TestNewServiceRequiresValidNetworkPSK(t *testing.T) {
	testPSK, _ := testNetwork(t)
	for _, psk := range []string{"", "short", testPSK[:len(testPSK)-1], testPSK[:62] + "zz"} {
		if _, err := NewService(psk, nil); err == nil {
			t.Errorf("NewService accepted a missing or malformed PSK")
		}
	}
	if _, err := hex.DecodeString(testPSK); err != nil {
		t.Fatal(err)
	}
}

func TestSamePSKConnectsAndDifferentPSKDoesNotJoin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	testPSK, domain := testNetwork(t)
	var joined atomic.Int32
	a := testService(t, testPSK, domain+"-a", func(peer.ID) { joined.Add(1) })
	defer a.Close()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	b := testService(t, testPSK, domain+"-b", nil)
	defer b.Close()
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.ConnectCandidate(ctx, b.AddrInfo()); err != nil {
		t.Fatalf("same-PSK candidate did not connect: %v", err)
	}
	if joined.Load() != 1 {
		t.Fatalf("successful connection should report join once, got %d", joined.Load())
	}

	c := testService(t, differentTestPSK(t, testPSK), domain+"-c", nil)
	defer c.Close()
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.ConnectCandidate(ctx, a.AddrInfo()); err == nil {
		t.Fatal("different-PSK candidate unexpectedly connected")
	}
}

func TestDuplicateCandidateIsNotReportedTwice(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var joined atomic.Int32
	testPSK, domain := testNetwork(t)
	a := testService(t, testPSK, domain+"-a", func(peer.ID) { joined.Add(1) })
	defer a.Close()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	b := testService(t, testPSK, domain+"-b", nil)
	defer b.Close()
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	info := b.AddrInfo()
	if err := a.ConnectCandidate(ctx, info); err != nil {
		t.Fatal(err)
	}
	if err := a.ConnectCandidate(ctx, info); err != nil {
		t.Fatal(err)
	}
	if joined.Load() != 1 {
		t.Fatalf("duplicate candidate reported %d joins, want 1", joined.Load())
	}

}

func TestDirectPeerCanBeDialedAgainAfterLastConnectionCloses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	testPSK, domain := testNetwork(t)
	var transitions []bool
	var transitionsMu sync.Mutex
	a := testService(t, testPSK, domain+"-redial-a", nil)
	a.SetConnectionHandler(func(_ peer.ID, online bool, _ int) {
		transitionsMu.Lock()
		transitions = append(transitions, online)
		transitionsMu.Unlock()
	})
	defer a.Close()
	b := testService(t, testPSK, domain+"-redial-b", nil)
	defer b.Close()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	info := b.AddrInfo()
	if err := a.ConnectCandidate(ctx, info); err != nil {
		t.Fatal(err)
	}
	if err := a.host.Network().ClosePeer(info.ID); err != nil {
		t.Fatal(err)
	}
	waitForOnlineState(t, a, info.ID, false)
	if err := a.ConnectCandidate(ctx, info); err != nil {
		t.Fatalf("redial after last close failed: %v", err)
	}
	waitForOnlineState(t, a, info.ID, true)
	transitionsMu.Lock()
	defer transitionsMu.Unlock()
	if len(transitions) != 3 || !transitions[0] || transitions[1] || !transitions[2] {
		t.Fatalf("direct peer transitions = %v, want online/offline/online", transitions)
	}
}

func TestLateSuccessfulDialResultDoesNotResurrectClosedConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	testPSK, domain := testNetwork(t)
	a := testService(t, testPSK, domain+"-late-a", nil)
	defer a.Close()
	b := testService(t, testPSK, domain+"-late-b", nil)
	defer b.Close()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	info := b.AddrInfo()
	realDial := a.dial
	a.dial = func(ctx context.Context, info peer.AddrInfo) error {
		if err := realDial(ctx, info); err != nil {
			return err
		}
		waitForOnlineState(t, a, info.ID, true)
		if err := a.host.Network().ClosePeer(info.ID); err != nil {
			return err
		}
		waitForOnlineState(t, a, info.ID, false)
		return nil
	}
	if err := a.ConnectCandidate(ctx, info); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	_, revived := a.joined[info.ID]
	a.mu.Unlock()
	if revived {
		t.Fatal("late successful dial result restored the online deduplication state")
	}
	for _, peer := range a.PeerSnapshots() {
		if peer.PeerID == info.ID.String() && peer.Online {
			t.Fatal("late successful dial result resurrected an already disconnected peer")
		}
	}
}

func waitForOnlineState(t *testing.T, service *Service, id peer.ID, online bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, peer := range service.PeerSnapshots() {
			if peer.PeerID == id.String() && peer.Online == online {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("peer %s did not reach online=%t", id, online)
}

func TestCloseStopsDiscoveryAndReleasesHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	testPSK, domain := testNetwork(t)
	s := testService(t, testPSK, domain, nil)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	info := s.AddrInfo()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.ConnectCandidate(ctx, info); err == nil {
		t.Fatal("closed service accepted a candidate")
	}
	_ = s.Close()
}

func newDialTestService(t *testing.T, dial func(context.Context, peer.AddrInfo) error) *Service {
	t.Helper()
	testPSK, _ := testNetwork(t)
	s, err := NewService(testPSK, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.started = true
	s.dial = dial
	return s
}

func TestConcurrentWaitersShareFailedDialResult(t *testing.T) {
	dialStarted := make(chan struct{})
	releaseDial := make(chan struct{})
	dialErr := errors.New("controlled dial failure")
	var dialCalls atomic.Int32
	s := newDialTestService(t, func(context.Context, peer.AddrInfo) error {
		if dialCalls.Add(1) == 1 {
			close(dialStarted)
		}
		<-releaseDial
		return dialErr
	})
	defer s.Close()
	info := peer.AddrInfo{ID: "shared-peer", Addrs: []multiaddr.Multiaddr{multiaddr.StringCast("/ip4/127.0.0.1/tcp/1")}}
	const callers = 16
	results := make(chan error, callers)
	go func() { results <- s.ConnectCandidate(context.Background(), info) }()
	<-dialStarted
	for i := 1; i < callers; i++ {
		go func() { results <- s.ConnectCandidate(context.Background(), info) }()
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		waiters := s.inFlight[info.ID].waiters
		s.mu.Unlock()
		if waiters == callers-1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d/%d callers joined the first dial", waiters, callers-1)
		}
		time.Sleep(time.Millisecond)
	}
	close(releaseDial)
	for i := 0; i < callers; i++ {
		if err := <-results; err != dialErr {
			t.Fatalf("caller received %v, want the shared dial error", err)
		}
	}
	if got := dialCalls.Load(); got != 1 {
		t.Fatalf("failed round dialed %d times, want exactly once", got)
	}
	if err := s.ConnectCandidate(context.Background(), info); err != dialErr {
		t.Fatalf("later independent retry got %v, want dial error", err)
	}
	if got := dialCalls.Load(); got != 2 {
		t.Fatalf("later independent retry dialed %d times, want twice total", got)
	}
}

func waitForWaiters(t *testing.T, s *Service, id peer.ID, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		call := s.inFlight[id]
		got := -1
		if call != nil {
			got = call.waiters
		}
		s.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("in-flight waiter count did not become %d", want)
}

func TestSamePeerMDNSFloodIsBoundedAndFailureCanRetry(t *testing.T) {
	dialStarted, releaseDial := make(chan struct{}), make(chan struct{})
	dialErr := errors.New("controlled dial failure")
	var dialCalls atomic.Int32
	s := newDialTestService(t, func(context.Context, peer.AddrInfo) error {
		if dialCalls.Add(1) == 1 {
			close(dialStarted)
			<-releaseDial
		}
		return dialErr
	})
	defer s.Close()
	info := peer.AddrInfo{ID: "bounded-peer", Addrs: []multiaddr.Multiaddr{multiaddr.StringCast("/ip4/127.0.0.1/tcp/1")}}
	first := make(chan error, 1)
	go func() { first <- s.ConnectCandidate(context.Background(), info) }()
	<-dialStarted
	results := make(chan error, maxFlightWaiters)
	for i := 0; i < maxFlightWaiters; i++ {
		go func() { results <- s.ConnectCandidate(context.Background(), info) }()
	}
	waitForWaiters(t, s, info.ID, maxFlightWaiters)
	if err := s.ConnectCandidate(context.Background(), info); err != ErrBusy {
		t.Fatalf("over-capacity explicit caller got %v, want ErrBusy", err)
	}
	const flood = 1000
	var callbacks sync.WaitGroup
	callbacks.Add(flood)
	for i := 0; i < flood; i++ {
		go func() { defer callbacks.Done(); _ = s.connectCandidate(context.Background(), info, true) }()
	}
	done := make(chan struct{})
	go func() { callbacks.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("same-peer mDNS callbacks blocked while original dial was held")
	}
	waitForWaiters(t, s, info.ID, maxFlightWaiters)
	if got := dialCalls.Load(); got != 1 {
		t.Fatalf("flood started %d dials before releasing original dial, want 1", got)
	}
	close(releaseDial)
	if err := <-first; err != dialErr {
		t.Fatalf("initial caller got %v, want shared failure", err)
	}
	for i := 0; i < maxFlightWaiters; i++ {
		if err := <-results; err != dialErr {
			t.Fatalf("waiter got %v, want shared failure", err)
		}
	}
	if err := s.ConnectCandidate(context.Background(), info); err != dialErr {
		t.Fatalf("independent retry got %v, want dial failure", err)
	}
	if got := dialCalls.Load(); got != 2 {
		t.Fatalf("independent retry made %d total dials, want 2", got)
	}
	s.mu.Lock()
	_, retained := s.inFlight[info.ID]
	s.mu.Unlock()
	if retained {
		t.Fatal("failed flight was not collected after waiters returned")
	}
}

func TestCanceledWaiterReleasesCapacity(t *testing.T) {
	dialStarted, releaseDial := make(chan struct{}), make(chan struct{})
	s := newDialTestService(t, func(context.Context, peer.AddrInfo) error {
		close(dialStarted)
		<-releaseDial
		return errors.New("controlled failure")
	})
	defer s.Close()
	info := peer.AddrInfo{ID: "cancel-peer", Addrs: []multiaddr.Multiaddr{multiaddr.StringCast("/ip4/127.0.0.1/tcp/1")}}
	go func() { _ = s.ConnectCandidate(context.Background(), info) }()
	<-dialStarted
	waitCtx, cancel := context.WithCancel(context.Background())
	waitResult := make(chan error, 1)
	go func() { waitResult <- s.ConnectCandidate(waitCtx, info) }()
	waitForWaiters(t, s, info.ID, 1)
	cancel()
	if err := <-waitResult; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter got %v", err)
	}
	waitForWaiters(t, s, info.ID, 0)
	replacement := make(chan error, 1)
	go func() { replacement <- s.ConnectCandidate(context.Background(), info) }()
	waitForWaiters(t, s, info.ID, 1)
	close(releaseDial)
	if err := <-replacement; err == nil || err.Error() != "controlled failure" {
		t.Fatalf("replacement waiter got %v, want shared dial failure", err)
	}
}

func TestSuccessfulConcurrentWaitersReportJoinOnce(t *testing.T) {
	dialStarted, releaseDial := make(chan struct{}), make(chan struct{})
	var dialCalls, joined atomic.Int32
	s := newDialTestService(t, func(context.Context, peer.AddrInfo) error {
		dialCalls.Add(1)
		close(dialStarted)
		<-releaseDial
		return nil
	})
	defer s.Close()
	s.onJoined = func(peer.ID) { joined.Add(1) }
	info := peer.AddrInfo{ID: "success-peer", Addrs: []multiaddr.Multiaddr{multiaddr.StringCast("/ip4/127.0.0.1/tcp/1")}}
	first := make(chan error, 1)
	go func() { first <- s.ConnectCandidate(context.Background(), info) }()
	<-dialStarted
	results := make(chan error, maxFlightWaiters)
	for i := 0; i < maxFlightWaiters; i++ {
		go func() { results <- s.ConnectCandidate(context.Background(), info) }()
	}
	waitForWaiters(t, s, info.ID, maxFlightWaiters)
	close(releaseDial)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxFlightWaiters; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if got := dialCalls.Load(); got != 1 {
		t.Fatalf("successful flight dialed %d times, want 1", got)
	}
	if got := joined.Load(); got != 1 {
		t.Fatalf("successful flight reported %d joins, want 1", got)
	}
}

func TestCloseCompletesWaitersAndLateSuccessDoesNotJoin(t *testing.T) {
	dialStarted, releaseDial := make(chan struct{}), make(chan struct{})
	var joined atomic.Int32
	s := newDialTestService(t, func(context.Context, peer.AddrInfo) error { close(dialStarted); <-releaseDial; return nil })
	s.onJoined = func(peer.ID) { joined.Add(1) }
	info := peer.AddrInfo{ID: "late-peer", Addrs: []multiaddr.Multiaddr{multiaddr.StringCast("/ip4/127.0.0.1/tcp/1")}}
	first := make(chan error, 1)
	go func() { first <- s.ConnectCandidate(context.Background(), info) }()
	<-dialStarted
	waiter := make(chan error, 1)
	go func() { waiter <- s.ConnectCandidate(context.Background(), info) }()
	waitForWaiters(t, s, info.ID, 1)
	s.mu.Lock()
	call := s.inFlight[info.ID]
	s.mu.Unlock()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-waiter; err != ErrClosed {
		t.Fatalf("waiter after close got %v, want ErrClosed", err)
	}
	s.mu.Lock()
	waitersAfterClose := call.waiters
	s.mu.Unlock()
	if waitersAfterClose != 0 {
		t.Fatalf("closed flight retained %d waiters after return", waitersAfterClose)
	}
	close(releaseDial)
	if err := <-first; err != ErrClosed {
		t.Fatalf("late successful dial got %v, want ErrClosed", err)
	}
	if got := joined.Load(); got != 0 {
		t.Fatalf("late dial reported %d joins after Close", got)
	}
}

func TestDirectConnectionLifecycleRequiresLastCloseBeforeOfflineAndAllowsReconnect(t *testing.T) {
	var transitions []bool
	s := newDialTestService(t, func(context.Context, peer.AddrInfo) error { return nil })
	s.onConnectionChange = func(_ peer.ID, online bool, _ int) { transitions = append(transitions, online) }
	defer s.Close()
	id := peer.ID("lifecycle-peer")
	s.connectionChanged(id, "conn-a", true)
	s.connectionChanged(id, "conn-b", true)
	s.connectionChanged(id, "conn-a", false)
	if got := s.PeerSnapshots(); len(got) != 1 || !got[0].Online || got[0].Connections != 1 {
		t.Fatalf("peer went offline while one direct connection remained: %+v", got)
	}
	s.connectionChanged(id, "conn-b", false)
	if got := s.PeerSnapshots(); len(got) != 1 || got[0].Online || got[0].Connections != 0 {
		t.Fatalf("peer did not go offline after its last direct connection closed: %+v", got)
	}
	s.connectionChanged(id, "conn-c", true)
	if got := s.PeerSnapshots(); len(got) != 1 || !got[0].Online || got[0].Connections != 1 {
		t.Fatalf("peer did not return online after a new direct connection: %+v", got)
	}
	if len(transitions) != 3 || !transitions[0] || transitions[1] || !transitions[2] {
		t.Fatalf("state callbacks = %v, want online, offline, online", transitions)
	}
}

func TestLateDisconnectCannotClearReplacementConnection(t *testing.T) {
	s := newDialTestService(t, func(context.Context, peer.AddrInfo) error { return nil })
	defer s.Close()
	id := peer.ID("replacement-peer")
	s.connectionChanged(id, "old", true)
	s.connectionChanged(id, "new", true)
	s.connectionChanged(id, "old", false)
	got := s.PeerSnapshots()
	if len(got) != 1 || !got[0].Online || got[0].Connections != 1 {
		t.Fatalf("late disconnect cleared a replacement connection: %+v", got)
	}
}

func TestMDNSFloodCannotExceedDialConcurrency(t *testing.T) {
	gate := make(chan struct{})
	var active, peak atomic.Int32
	s := newDialTestService(t, func(context.Context, peer.AddrInfo) error {
		n := active.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		<-gate
		active.Add(-1)
		return errors.New("candidate not reachable")
	})
	defer s.Close()
	const candidates = 1000
	var callbacks sync.WaitGroup
	callbacks.Add(candidates)
	for i := 0; i < candidates; i++ {
		go func(i int) {
			defer callbacks.Done()
			info := peer.AddrInfo{ID: peer.ID(fmt.Sprintf("flood-peer-%d", i)), Addrs: []multiaddr.Multiaddr{multiaddr.StringCast("/ip4/127.0.0.1/tcp/1")}}
			notifee{owner: s}.HandlePeerFound(info)
		}(i)
	}
	deadline := time.After(2 * time.Second)
	for peak.Load() < maxConcurrentDials {
		select {
		case <-deadline:
			t.Fatal("flood did not exercise the configured dial limit")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if got := peak.Load(); got != maxConcurrentDials {
		t.Fatalf("peak concurrent dials = %d, want limit %d", got, maxConcurrentDials)
	}
	if got := len(s.dialSlots); got != maxConcurrentDials {
		t.Fatalf("dial slots retained %d permits while saturated, want %d", got, maxConcurrentDials)
	}
	close(gate)
	callbacks.Wait()
}
