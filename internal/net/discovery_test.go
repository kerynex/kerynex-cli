package net

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
)

func TestDiscoveryRecoversAndRefreshesEndpoint(t *testing.T) {
	var calls atomic.Int32
	var base string
	const path = apiv1connect.AuthServiceGetClientConfigProcedure
	mux := http.NewServeMux()
	mux.Handle(path, connect.NewUnaryHandler(path, func(_ context.Context, r *connect.Request[apiv1.GetClientConfigRequest]) (*connect.Response[apiv1.GetClientConfigResponse], error) {
		if r.Header().Get("Authorization") != "" {
			t.Error("discovery carried credentials")
		}
		n := calls.Add(1)
		if n == 1 {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("offline"))
		}
		endpoint := "ws" + strings.TrimPrefix(base, "http") + "/stale"
		if n == 2 {
			endpoint = "ws://example.test/ws?invalid=1"
		}
		if n >= 4 {
			endpoint = "wss://example.test/new"
		}
		return connect.NewResponse(&apiv1.GetClientConfigResponse{Gateway: &apiv1.GatewayEndpoints{WsUrl: endpoint}, Login: &apiv1.LoginConfig{EmailEnabled: true}}), nil
	}))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	base = srv.URL
	tokens := NewTokenStore()
	tokens.SetTokens("test", "unused")
	rpc := NewRPCClient(base, tokens, RPCCallbacks{})
	initial, _, err := rpc.Discover(t.Context())
	if err == nil || initial != "" {
		t.Fatal("expected offline discovery")
	}
	w := NewWSClient(initial, tokens, nil, WSCallbacks{})
	w.SetDiscovery(rpc)
	if _, err = w.endpoint(t.Context()); err == nil {
		t.Fatal("invalid endpoint accepted")
	}
	if err = w.connectOnce(t.Context(), ""); err == nil {
		t.Fatal("stale dial succeeded")
	}
	target, err := w.NewSession().endpoint(t.Context())
	if err != nil || target != "wss://example.test/new" || calls.Load() != 4 {
		t.Fatal("did not recover after stale gateway")
	}
	target, login, err := rpc.Discover(t.Context())
	if err != nil || !login.EmailOnly || login.PhoneOnly || target == "" {
		t.Fatal("lost login configuration")
	}
}

func TestCloseCancelsDiscovery(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		_, _ = http.MaxBytesReader(w, r.Body, 1024).Read(make([]byte, 1024))
		select {
		case <-r.Context().Done():
		case <-time.After(4 * time.Second):
		}
	}))
	defer srv.Close()
	tokens := NewTokenStore()
	w := NewWSClient("", tokens, nil, WSCallbacks{})
	w.SetDiscovery(NewRPCClient(srv.URL, tokens, RPCCallbacks{}))
	done := make(chan error, 1)
	go func() { done <- w.connectOnce(t.Context(), "") }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("discovery did not start")
	}
	w.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("unexpected discovery success")
		}
	case <-time.After(time.Second):
		t.Fatal("discovery did not stop")
	}
}
