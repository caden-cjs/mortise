package capability

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func manifest(origin string) string {
	return fmt.Sprintf(`{"version":1,"instance":"lab","origin":%q,"capabilities":[{"id":"demo.status","description":"read","version":"1","output":"status","permission":"media.read","effect":"read","path":"/v1/status","properties":{"name":{"type":"string"},"page":{"type":"integer"},"active":{"type":"boolean"}},"required":["name"]}]}`, origin)
}
func TestExplicitOnly(t *testing.T) {
	base := manifest("http://127.0.0.1:1234")
	for _, pair := range [][2]string{{"http://127.0.0.1:1234", "http://other.invalid"}, {"http://127.0.0.1:1234", "https://key@other.invalid"}, {"http://127.0.0.1:1234", "https://other.invalid/override"}, {"\"read\",\"path\"", "\"write\",\"path\""}, {"\"integer\"", "\"unknown\""}, {"\"/v1/status\"", "\"/../private\""}, {"\"required\"", "\"extra\":1,\"required\""}, {"\"demo.status\"", "\"demo status\""}} {
		if _, e := New([]byte(strings.Replace(base, pair[0], pair[1], 1)), ""); e == nil {
			t.Errorf("accepted invalid manifest change %s", pair[1])
		}
	}
}
func TestCall(t *testing.T) {
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/status" || r.Header.Get("Authorization") != "Bearer caller" {
			t.Error("wrong boundary")
		}
		if r.URL.Query().Get("name") != "a&b" || r.URL.Query().Get("active") != "true" || r.URL.Query().Get("page") != "2" {
			t.Error("argument encoding")
		}
		fmt.Fprint(w, `{"status":"succeeded","data":{"read":true}}`)
	}))
	defer s.Close()
	n, e := New([]byte(manifest(s.URL)), "caller")
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	for _, raw := range []string{`{"name":null}`, `{"name":1}`, `{"name":"x","extra":true}`, `{}`, `{"name":"x","page":1.3}`, `[]`, `{} {}`} {
		if r := n.Call(ctx, "demo.status", json.RawMessage(raw)); r.Error == nil || r.Error.Code != "INVALID_ARGUMENT" {
			t.Errorf("accepted %s", raw)
		}
	}
	if r := n.Call(ctx, "other", nil); r.Error.Code != "UNKNOWN_CAPABILITY" {
		t.Fatal(r)
	}
	if hits.Load() != 0 {
		t.Fatal("dispatched invalid input")
	}
	if r := n.Call(ctx, "demo.status", json.RawMessage(`{"name":"a&b","page":2,"active":true}`)); r.Status != "succeeded" || string(r.Data) != `{"read":true}` {
		t.Fatal(r)
	}
	n.credential = ""
	if r := n.Call(ctx, "demo.status", json.RawMessage(`{"name":"x"}`)); r.Error.Code != "UNAUTHORIZED" || hits.Load() != 1 {
		t.Fatal(r)
	}
}
func TestBoundedFailure(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { otherHits.Add(1) }))
	defer other.Close()
	for _, tc := range []struct {
		name, code string
		fn         http.HandlerFunc
	}{
		{"redirect", "UPSTREAM_ERROR", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 302) }},
		{"truncated", "INVALID_RESPONSE", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"a":`) }},
		{"oversize", "INVALID_RESPONSE", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `"`, strings.Repeat("a", MaxBytes), `"`) }},
		{"denied", "FORBIDDEN", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(403)
			fmt.Fprint(w, "sensitive upstream detail")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(tc.fn)
			defer s.Close()
			n, e := New([]byte(manifest(s.URL)), "caller")
			if e != nil {
				t.Fatal(e)
			}
			r := n.Call(context.Background(), "demo.status", json.RawMessage(`{"name":"x"}`))
			if r.Error == nil || r.Error.Code != tc.code || len(r.Data) > 0 {
				t.Fatal(r)
			}
		})
	}
	if otherHits.Load() != 0 {
		t.Fatal("followed redirect")
	}
}

func TestBusinessStatus(t *testing.T) {
	for _, tc := range []struct{ body, status, code string }{
		{`{"status":"pending","operationId":"op-test"}`, "pending", ""},
		{`{"status":"unknown","error":{"code":"INCOMPLETE","message":"incomplete","next":"inspect"}}`, "unknown", "INCOMPLETE"},
		{`{"status":"failed","error":{"code":"DENIED_SCOPE","message":"no scope","next":"request read"}}`, "failed", "DENIED_SCOPE"},
		{`{"status":"pending"}`, "failed", "INVALID_RECEIPT"},
		{`{"data":null}`, "failed", "INVALID_RECEIPT"},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tc.body) }))
		n, e := New([]byte(manifest(s.URL)), "caller")
		if e != nil {
			t.Fatal(e)
		}
		res := n.Call(context.Background(), "demo.status", json.RawMessage(`{"name":"demo"}`))
		s.Close()
		if res.Status != tc.status || (tc.code != "" && (res.Error == nil || res.Error.Code != tc.code)) {
			t.Fatal(res, tc)
		}
	}
}
