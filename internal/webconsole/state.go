package webconsole

import (
	"sort"
	"sync"
	"time"
)

const (
	maxEvents       = 128
	maxOfflinePeers = 256
)

type Peer struct {
	PeerID      string    `json:"peerId"`
	Online      bool      `json:"online"`
	Connections int       `json:"connections"`
	LastSeen    time.Time `json:"lastSeen"`
}

type Event struct {
	Sequence uint64    `json:"sequence"`
	At       time.Time `json:"at"`
	PeerID   string    `json:"peerId"`
	Status   string    `json:"status"`
}

type Node struct {
	PeerID string `json:"peerId"`
	Status string `json:"status"`
}

type Snapshot struct {
	GeneratedAt     time.Time `json:"generatedAt"`
	Node            Node      `json:"node"`
	Peers           []Peer    `json:"peers"`
	Events          []Event   `json:"events"`
	EventsTruncated bool      `json:"eventsTruncated"`
	Stale           bool      `json:"stale"`
}

type State struct {
	mu        sync.RWMutex
	localID   string
	peers     map[string]Peer
	events    []Event
	sequence  uint64
	truncated bool
	stale     bool
}

func NewState(localPeerID string) *State {
	return &State{localID: localPeerID, peers: make(map[string]Peer)}
}

func (s *State) SetLocalPeerID(localPeerID string) {
	s.mu.Lock()
	s.localID = localPeerID
	s.mu.Unlock()
}

func (s *State) UpdatePeer(peer Peer) {
	if peer.PeerID == "" {
		return
	}
	s.mu.Lock()
	s.peers[peer.PeerID] = peer
	s.trimPeersLocked()
	s.mu.Unlock()
}

func (s *State) SetPeers(peers []Peer) {
	s.mu.Lock()
	if s.peers == nil {
		s.peers = make(map[string]Peer, len(peers))
	}
	for _, peer := range peers {
		if peer.PeerID == "" {
			continue
		}
		current, exists := s.peers[peer.PeerID]
		if !exists || !current.LastSeen.After(peer.LastSeen) {
			s.peers[peer.PeerID] = peer
		}
	}
	s.trimPeersLocked()
	s.mu.Unlock()
}

func (s *State) trimPeersLocked() {
	ids := make([]string, 0, len(s.peers))
	for id := range s.peers {
		if !s.peers[id].Online {
			ids = append(ids, id)
		}
	}
	if len(ids) <= maxOfflinePeers {
		return
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := s.peers[ids[i]], s.peers[ids[j]]
		return a.LastSeen.Before(b.LastSeen)
	})
	for _, id := range ids[:len(ids)-maxOfflinePeers] {
		delete(s.peers, id)
	}
}

func (s *State) Record(peerID, status string) {
	if status != "joined" && status != "left" {
		return
	}
	s.mu.Lock()
	s.recordLocked(peerID, status)
	s.mu.Unlock()
}

func (s *State) ChangePeer(peer Peer, status string) {
	s.mu.Lock()
	if peer.PeerID != "" {
		s.peers[peer.PeerID] = peer
	}
	if status == "joined" || status == "left" {
		s.recordLocked(peer.PeerID, status)
	}
	s.trimPeersLocked()
	s.mu.Unlock()
}

func (s *State) recordLocked(peerID, status string) {
	s.sequence++
	s.events = append(s.events, Event{Sequence: s.sequence, At: time.Now().UTC(), PeerID: peerID, Status: status})
	if len(s.events) > maxEvents {
		s.events = append([]Event(nil), s.events[len(s.events)-maxEvents:]...)
		s.truncated = true
	}
}

func (s *State) SetStale(stale bool) {
	s.mu.Lock()
	s.stale = stale
	s.mu.Unlock()
}

func (s *State) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	peers := make([]Peer, 0, len(s.peers))
	for _, peer := range s.peers {
		peers = append(peers, peer)
	}
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Online != peers[j].Online {
			return peers[i].Online
		}
		if peers[i].LastSeen.Equal(peers[j].LastSeen) {
			return peers[i].PeerID < peers[j].PeerID
		}
		return peers[i].LastSeen.After(peers[j].LastSeen)
	})
	return Snapshot{GeneratedAt: time.Now().UTC(), Node: Node{PeerID: s.localID, Status: "running"}, Peers: peers, Events: append([]Event(nil), s.events...), EventsTruncated: s.truncated, Stale: s.stale}
}
