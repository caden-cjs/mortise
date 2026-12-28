package discovery

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
)

func TestMDNSFindsAndConnectsSamePSKPeer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	testPSK, serviceName := testNetwork(t)
	joined := make(chan peer.ID, 2)
	a := testService(t, testPSK, serviceName, func(id peer.ID) { joined <- id })
	defer a.Close()
	b := testService(t, testPSK, serviceName, func(id peer.ID) { joined <- id })
	defer b.Close()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[peer.ID]bool{a.AddrInfo().ID: false, b.AddrInfo().ID: false}
	for len(want) > 0 {
		select {
		case id := <-joined:
			if _, ok := want[id]; ok {
				delete(want, id)
			}
		case <-ctx.Done():
			t.Fatalf("mDNS did not yield successful private-network joins for both peers; remaining=%v: %v", want, ctx.Err())
		}
	}
}

func TestStaleCandidateDoesNotReportJoin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	testPSK, serviceName := testNetwork(t)
	var joins atomic.Int32
	observer := testService(t, testPSK, serviceName, func(peer.ID) { joins.Add(1) })
	defer observer.Close()
	stale := testService(t, testPSK, serviceName, nil)
	if err := stale.Start(ctx); err != nil {
		t.Fatal(err)
	}
	candidate := stale.AddrInfo()
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	if err := observer.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := observer.ConnectCandidate(ctx, candidate); err == nil {
		t.Fatal("unavailable candidate unexpectedly connected")
	}
	if joins.Load() != 0 {
		t.Fatalf("unavailable candidate reported %d joins", joins.Load())
	}
}
