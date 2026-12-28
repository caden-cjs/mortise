package webconsole

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestValidateBindIPRequiresRFC1918IPv4(t *testing.T) {
	for _, address := range []string{"10.20.30.40", "172.16.1.2", "172.31.255.254", "192.168.1.9"} {
		if err := ValidateBindIP(address); err != nil {
			t.Errorf("ValidateBindIP(%q): %v", address, err)
		}
	}
	for _, address := range []string{"127.0.0.1", "169.254.1.2", "172.15.0.1", "172.32.0.1", "192.0.2.1", "8.8.8.8", "::1", "::ffff:192.168.1.9", "0.0.0.0", "192.168.1.2:80"} {
		if err := ValidateBindIP(address); err == nil {
			t.Errorf("ValidateBindIP(%q) unexpectedly succeeded", address)
		}
	}
	if err := ValidateBindIP(""); err != nil {
		t.Fatalf("default bind address rejected: %v", err)
	}
}

func TestPrivateBindHandlerKeepsStrictHostAndOriginChecks(t *testing.T) {
	handler := NewHandler(NewState("local-peer"), "192.168.1.9:43127")
	for _, tc := range []struct {
		host, origin string
		want         int
	}{
		{"192.168.1.9:43127", "http://192.168.1.9:43127", http.StatusOK},
		{"192.168.1.10:43127", "", http.StatusForbidden},
		{"192.168.1.9:43127", "http://192.168.1.10:43127", http.StatusForbidden},
		{"192.168.1.9:43127", "https://192.168.1.9:43127", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://192.168.1.9:43127/api/v1/snapshot", nil)
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("Host=%q Origin=%q status=%d, want %d", tc.host, tc.origin, rec.Code, tc.want)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("missing security headers for Host=%q: %v", tc.host, rec.Header())
		}
	}
}

func TestHandlerRejectsForeignHostAndOrigin(t *testing.T) {
	state := NewState("local-peer")
	handler := NewHandler(state, "127.0.0.1:43127")
	for _, tc := range []struct{ name, host, origin string }{
		{name: "foreign host", host: "attacker.example"},
		{name: "foreign origin", host: "127.0.0.1:43127", origin: "https://attacker.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:43127/api/v1/snapshot", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
	}
}

func TestHandlerIsReadOnlyNonCacheableAndNotFrameable(t *testing.T) {
	state := NewState("local-peer")
	handler := NewHandler(state, "127.0.0.1:43127")
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		req := httptest.NewRequest(method, "http://127.0.0.1:43127/api/v1/snapshot", strings.NewReader("ignored"))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s status = %d, want 405", method, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:43127/api/v1/snapshot", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("snapshot status/cache = %d/%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("missing frame protection headers: %v", rec.Header())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotUsesBoundedEventHistoryAndWhitelist(t *testing.T) {
	state := NewState("local-peer")
	for i := 0; i < maxEvents+1; i++ {
		state.Record("peer", "joined")
	}
	state.SetStale(true)
	snapshot := state.Snapshot()
	if len(snapshot.Events) != maxEvents || !snapshot.EventsTruncated || !snapshot.Stale {
		t.Fatalf("unexpected bounded/stale snapshot: %+v", snapshot)
	}
	blob, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"secret", "token", "address", "error"} {
		if strings.Contains(strings.ToLower(string(blob)), forbidden) {
			t.Fatalf("snapshot leaked forbidden field %q: %s", forbidden, blob)
		}
	}
}

func TestPeerSyncPreservesNewerTransitionsAndAllOnlinePeers(t *testing.T) {
	state := NewState("local")
	old := time.Now().UTC()
	state.ChangePeer(Peer{PeerID: "peer-a", Online: true, Connections: 1, LastSeen: old.Add(time.Second)}, "joined")
	state.SetPeers([]Peer{{PeerID: "peer-a", LastSeen: old}})
	for i := 0; i < maxOfflinePeers+2; i++ {
		state.UpdatePeer(Peer{PeerID: fmt.Sprintf("offline-%03d", i), LastSeen: old.Add(time.Duration(i) * time.Second)})
	}
	snapshot := state.Snapshot()
	if len(snapshot.Peers) != maxOfflinePeers+1 {
		t.Fatalf("peer snapshot size = %d, want one online plus %d offline", len(snapshot.Peers), maxOfflinePeers)
	}
	if !snapshot.Peers[0].Online || snapshot.Peers[0].PeerID != "peer-a" {
		t.Fatalf("newer online transition was replaced by stale polling data: %+v", snapshot.Peers[0])
	}
}

func TestListenServesEmbeddedConsoleAndReleasesPort(t *testing.T) {
	server, err := Listen(NewState("local-peer"), "")
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(server.URL())
	if err != nil {
		t.Fatal(err)
	}
	if address.Hostname() != "127.0.0.1" {
		t.Fatalf("listener is not loopback-only: %s", server.URL())
	}
	response, err := http.Get(server.URL())
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(response.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("embedded console response = %d, headers=%v", response.StatusCode, response.Header)
	}
	css, err := http.Get(server.URL() + "assets/console.css")
	if err != nil {
		t.Fatal(err)
	}
	cssBody, err := io.ReadAll(css.Body)
	_ = css.Body.Close()
	if err != nil || css.StatusCode != http.StatusOK || !strings.Contains(string(cssBody), ".topbar") {
		t.Fatalf("embedded stylesheet unavailable: status=%d err=%v", css.StatusCode, err)
	}
	api, err := http.Get(server.URL() + "api/v1/snapshot")
	if err != nil {
		t.Fatal(err)
	}
	_ = api.Body.Close()
	if api.StatusCode != http.StatusOK {
		t.Fatalf("snapshot status = %d", api.StatusCode)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := server.Close(ctx); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", address.Host, 100*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("console listener still accepted connections after Close")
	}
}
