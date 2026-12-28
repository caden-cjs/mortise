package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestDiscoverRequiresDedicatedNetworkPSK(t *testing.T) {
	t.Setenv("MORTISE_NETWORK_PSK", "")
	t.Setenv("MORTISE_TOKEN", "existing-http-bearer-must-not-be-used")
	var out, diag bytes.Buffer
	if code := run([]string{"discover"}, strings.NewReader(""), &out, &diag); code != 2 {
		t.Fatalf("missing network PSK exit = %d, want 2", code)
	}
	if !strings.Contains(diag.String(), "MORTISE_NETWORK_PSK") {
		t.Fatalf("missing dedicated PSK diagnostic: %q", diag.String())
	}
	if strings.Contains(diag.String(), "existing-http-bearer-must-not-be-used") || strings.Contains(out.String(), "existing-http-bearer-must-not-be-used") {
		t.Fatal("HTTP bearer token was exposed or treated as the network PSK")
	}
}

func TestDiscoverRejectsInvalidWebBindBeforeStarting(t *testing.T) {
	t.Setenv("MORTISE_NETWORK_PSK", "")
	for _, args := range [][]string{
		{"discover", "--web-bind", "192.168.1.9"},
		{"discover", "--web", "--web-bind", "8.8.8.8"},
		{"discover", "--web", "--web-bind", "127.0.0.1"},
		{"discover", "--web", "--web-bind", "::1"},
	} {
		var out, diag bytes.Buffer
		if code := run(args, strings.NewReader(""), &out, &diag); code != 2 {
			t.Errorf("run(%q) exit = %d, want 2", args, code)
		}
		if strings.Contains(diag.String(), "MORTISE_NETWORK_PSK") {
			t.Errorf("run(%q) reached service startup before argument rejection", args)
		}
	}
}
