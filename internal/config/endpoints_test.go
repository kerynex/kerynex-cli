package config

import "testing"

func TestEndpointBoundaries(t *testing.T) {
	const defaultAPI = "https://kerynex.codectn.com"
	const ws = "wss://kerynex.codectn.com/ws"
	if !IsDefaultServer(defaultAPI+":443/") || IsDefaultServer(defaultAPI+".invalid") {
		t.Fatal("unexpected default service match")
	}
	for _, tc := range []struct {
		api, ws string
		ok      bool
	}{
		{defaultAPI, ws, true}, {defaultAPI, ws + "2", false}, {defaultAPI, "wss://elsewhere.example/ws", false},
		{"https://example.org", ws, false}, {"https://example.org", "ws://example.org/ws", false},
		{"http://localhost:8080", "ws://localhost:8444/ws", true},
		{"https://user@example.org", "wss://example.org/ws", false},
		{defaultAPI, ws + "?query=1", false},
	} {
		if (ValidateGateway(tc.api, tc.ws) == nil) != tc.ok {
			t.Errorf("unexpected result for %v", tc)
		}
	}
}

func TestVerificationFlag(t *testing.T) {
	if PasswordOnly("") || PasswordOnly("media, push") || !PasswordOnly(" media, Verification") {
		t.Fatal("invalid verification flag")
	}
}
