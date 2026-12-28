package discovery

import (
	"context"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"

	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/pnet"
	"github.com/libp2p/go-libp2p/p2p/discovery/mdns"
	"github.com/multiformats/go-multiaddr"
)

const mdnsServiceName = "mortise-discovery-v1"

const (
	maxConcurrentDials = 4
	maxFlightWaiters   = 16
	maxOfflinePeers    = 256
)

var (
	ErrNotStarted = errors.New("discovery service not started")
	ErrClosed     = errors.New("discovery service closed")
	ErrBusy       = errors.New("discovery candidate busy")
)

type Service struct {
	mu                 sync.Mutex
	key                pnet.PSK
	host               host.Host
	mdns               mdns.Service
	serviceName        string
	dial               func(context.Context, peer.AddrInfo) error
	dialSlots          chan struct{}
	joined             map[peer.ID]struct{}
	connections        map[peer.ID]map[string]struct{}
	lastSeen           map[peer.ID]time.Time
	inFlight           map[peer.ID]*flight
	onJoined           func(peer.ID)
	onConnectionChange func(peer.ID, bool, int)
	done               chan struct{}
	closeDone          chan struct{}
	closeErr           error
	started            bool
	closed             bool
}

type flight struct {
	done    chan struct{}
	err     error
	waiters int
}

type notifee struct{ owner *Service }

type networkObserver struct{ owner *Service }

func (networkObserver) Listen(network.Network, multiaddr.Multiaddr)      {}
func (networkObserver) ListenClose(network.Network, multiaddr.Multiaddr) {}
func (networkObserver) OpenedStream(network.Network, network.Stream)     {}
func (networkObserver) ClosedStream(network.Network, network.Stream)     {}
func (n networkObserver) Connected(_ network.Network, conn network.Conn) {
	n.owner.connectionChanged(conn.RemotePeer(), conn.ID(), true)
}
func (n networkObserver) Disconnected(_ network.Network, conn network.Conn) {
	n.owner.connectionChanged(conn.RemotePeer(), conn.ID(), false)
}

type PeerSnapshot struct {
	PeerID      string    `json:"peerId"`
	Online      bool      `json:"online"`
	Connections int       `json:"connections"`
	LastSeen    time.Time `json:"lastSeen"`
}

func (n notifee) HandlePeerFound(info peer.AddrInfo) {
	n.owner.markSeen(info.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = n.owner.connectCandidate(ctx, info, true)
	cancel()
}

// NewService accepts a 32-byte PSK encoded as exactly 64 hexadecimal digits.
func NewService(encodedPSK string, onJoined func(peer.ID)) (*Service, error) {
	if len(encodedPSK) != 64 {
		return nil, errors.New("MORTISE_NETWORK_PSK must be 64 hexadecimal characters")
	}
	key, err := hex.DecodeString(encodedPSK)
	if err != nil || len(key) != 32 {
		return nil, errors.New("MORTISE_NETWORK_PSK must be 64 hexadecimal characters")
	}
	return &Service{
		key:         pnet.PSK(key),
		serviceName: mdnsServiceName,
		onJoined:    onJoined,
		dialSlots:   make(chan struct{}, maxConcurrentDials),
		joined:      make(map[peer.ID]struct{}),
		connections: make(map[peer.ID]map[string]struct{}),
		lastSeen:    make(map[peer.ID]time.Time),
		inFlight:    make(map[peer.ID]*flight),
		done:        make(chan struct{}),
		closeDone:   make(chan struct{}),
	}, nil
}

func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.started {
		return errors.New("discovery service already started")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	h, err := libp2p.New(
		libp2p.ListenAddrStrings("/ip4/0.0.0.0/tcp/0"),
		libp2p.PrivateNetwork(s.key),
	)
	if err != nil {
		return err
	}
	service := mdns.NewMdnsService(h, s.serviceName, notifee{owner: s})
	observer := networkObserver{owner: s}
	h.Network().Notify(observer)
	if err := service.Start(); err != nil {
		h.Network().StopNotify(observer)
		_ = h.Close()
		return err
	}
	s.host = h
	s.mdns = service
	s.dial = h.Connect
	s.started = true
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-s.done:
		}
	}()
	return nil
}

func (s *Service) AddrInfo() peer.AddrInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.host == nil || s.closed {
		return peer.AddrInfo{}
	}
	return peer.AddrInfo{ID: s.host.ID(), Addrs: append([]multiaddr.Multiaddr(nil), s.host.Addrs()...)}
}

func (s *Service) ConnectCandidate(ctx context.Context, info peer.AddrInfo) error {
	return s.connectCandidate(ctx, info, false)
}

func (s *Service) connectCandidate(ctx context.Context, info peer.AddrInfo, dropWhenBusy bool) error {
	if info.ID == "" || len(info.Addrs) == 0 {
		return errors.New("candidate has no peer ID or addresses")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if !s.started || s.dial == nil {
		s.mu.Unlock()
		return ErrNotStarted
	}
	if _, ok := s.joined[info.ID]; ok {
		s.mu.Unlock()
		return nil
	}
	if call, ok := s.inFlight[info.ID]; ok {
		if call.waiters >= maxFlightWaiters {
			s.mu.Unlock()
			return ErrBusy
		}
		call.waiters++
		s.mu.Unlock()
		var result error
		select {
		case <-call.done:
			result = call.err
		case <-ctx.Done():
			result = ctx.Err()
		}
		s.releaseWaiter(call)
		return result
	}
	call := &flight{done: make(chan struct{})}
	s.inFlight[info.ID] = call
	dial := s.dial
	s.mu.Unlock()

	if dropWhenBusy {
		select {
		case s.dialSlots <- struct{}{}:
		default:
			err := errors.New("discovery dial capacity is full")
			s.finishFlight(info.ID, call, err)
			return err
		}
	} else {
		select {
		case s.dialSlots <- struct{}{}:
		case <-ctx.Done():
			s.finishFlight(info.ID, call, ctx.Err())
			return ctx.Err()
		case <-s.done:
			s.finishFlight(info.ID, call, ErrClosed)
			return ErrClosed
		}
	}
	defer func() { <-s.dialSlots }()

	err := dial(ctx, info)
	s.mu.Lock()
	if s.inFlight[info.ID] != call {
		result := call.err
		s.mu.Unlock()
		return result
	}
	if err != nil {
		s.finishFlightLocked(info.ID, call, err)
		s.mu.Unlock()
		return err
	}
	if s.closed {
		s.finishFlightLocked(info.ID, call, ErrClosed)
		s.mu.Unlock()
		return ErrClosed
	}
	var callback func()
	if s.host == nil {
		callback = s.setOnlineLocked(info.ID)
	}
	s.finishFlightLocked(info.ID, call, nil)
	s.mu.Unlock()
	if callback != nil {
		callback()
	}
	return nil
}

func (s *Service) finishFlight(id peer.ID, call *flight, err error) {
	s.mu.Lock()
	s.finishFlightLocked(id, call, err)
	s.mu.Unlock()
}

func (s *Service) releaseWaiter(call *flight) {
	s.mu.Lock()
	if call.waiters > 0 {
		call.waiters--
	}
	s.mu.Unlock()
}

func (s *Service) finishFlightLocked(id peer.ID, call *flight, err error) {
	if s.inFlight[id] != call {
		return
	}
	call.err = err
	delete(s.inFlight, id)
	close(call.done)
}

func (s *Service) markSeen(id peer.ID) {
	if id == "" {
		return
	}
	s.mu.Lock()
	if !s.closed {
		s.lastSeen[id] = time.Now().UTC()
		s.trimPeersLocked()
	}
	s.mu.Unlock()
}

func (s *Service) setOnlineLocked(id peer.ID) func() {
	if _, ok := s.joined[id]; ok {
		return nil
	}
	s.joined[id] = struct{}{}
	callback := s.onJoined
	if callback == nil {
		return nil
	}
	return func() { callback(id) }
}

func (s *Service) connectionChanged(id peer.ID, connectionID string, connected bool) {
	if id == "" || connectionID == "" {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.lastSeen[id] = time.Now().UTC()
	connections := s.connections[id]
	if connected {
		if connections == nil {
			connections = make(map[string]struct{})
			s.connections[id] = connections
		}
		connections[connectionID] = struct{}{}
	} else if connections != nil {
		delete(connections, connectionID)
		if len(connections) == 0 {
			delete(s.connections, id)
			connections = nil
		}
	}
	_, wasOnline := s.joined[id]
	online := len(connections) > 0
	var joined func()
	if online {
		joined = s.setOnlineLocked(id)
	} else if wasOnline {
		delete(s.joined, id)
	}
	s.trimPeersLocked()
	callback, count := s.onConnectionChange, len(connections)
	changed := online != wasOnline
	s.mu.Unlock()
	if joined != nil {
		joined()
	}
	if changed && callback != nil {
		callback(id, online, count)
	}
}

func (s *Service) SetConnectionHandler(handler func(peer.ID, bool, int)) {
	s.mu.Lock()
	s.onConnectionChange = handler
	s.mu.Unlock()
}

func (s *Service) PeerSnapshots() []PeerSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	peers := make([]PeerSnapshot, 0, len(s.lastSeen))
	for id, seen := range s.lastSeen {
		count := len(s.connections[id])
		peers = append(peers, PeerSnapshot{PeerID: id.String(), Online: count > 0, Connections: count, LastSeen: seen})
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].PeerID < peers[j].PeerID })
	return peers
}

func (s *Service) trimPeersLocked() {
	ids := make([]peer.ID, 0, len(s.lastSeen))
	for id := range s.lastSeen {
		if _, online := s.connections[id]; !online {
			ids = append(ids, id)
		}
	}
	if len(ids) <= maxOfflinePeers {
		return
	}
	sort.Slice(ids, func(i, j int) bool {
		return s.lastSeen[ids[i]].Before(s.lastSeen[ids[j]])
	})
	for _, id := range ids[:len(ids)-maxOfflinePeers] {
		delete(s.lastSeen, id)
		delete(s.connections, id)
		delete(s.joined, id)
	}
}

func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		closeDone := s.closeDone
		s.mu.Unlock()
		<-closeDone
		s.mu.Lock()
		err := s.closeErr
		s.mu.Unlock()
		return err
	}
	s.closed = true
	close(s.done)
	for id, call := range s.inFlight {
		s.finishFlightLocked(id, call, ErrClosed)
	}
	service, h := s.mdns, s.host
	s.mu.Unlock()

	var errs []error
	if service != nil {
		if err := service.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if h != nil {
		h.Network().StopNotify(networkObserver{owner: s})
		if err := h.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	err := errors.Join(errs...)
	s.mu.Lock()
	s.closeErr = err
	close(s.closeDone)
	s.mu.Unlock()
	return err
}
