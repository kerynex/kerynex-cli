package net

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	kxerr "github.com/kerynex/kerynex-proto/errors"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

func refreshServer(t *testing.T, fn func() error) *RPCClient {
	t.Helper()
	mux := http.NewServeMux()
	const path = apiv1connect.AuthServiceRefreshTokenProcedure
	mux.Handle(path, connect.NewUnaryHandler(path, func(context.Context, *connect.Request[apiv1.RefreshTokenRequest]) (*connect.Response[apiv1.RefreshTokenResponse], error) {
		if err := fn(); err != nil {
			return nil, err
		}
		return connect.NewResponse(&apiv1.RefreshTokenResponse{AccessToken: "after", RefreshToken: "rotated"}), nil
	}))
	const profile = apiv1connect.UserServiceGetProfileProcedure
	mux.Handle(profile, connect.NewUnaryHandler(profile, func(_ context.Context, r *connect.Request[apiv1.GetProfileRequest]) (*connect.Response[apiv1.GetProfileResponse], error) {
		if r.Header().Get("Authorization") != "Bearer after" {
			return nil, kxerr.ToConnect(kxerr.ErrInvalidToken)
		}
		return connect.NewResponse(&apiv1.GetProfileResponse{}), nil
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := NewRPCClient(srv.URL, NewTokenStore(), RPCCallbacks{})
	client.SetTokens("before", "original")
	return client
}

func TestConcurrentUnauthorizedCallsRotateOnce(t *testing.T) {
	var calls, updates atomic.Int32
	client := refreshServer(t, func() error { calls.Add(1); return nil })
	client.SetCallbacks(RPCCallbacks{OnTokenRefreshed: func(string, string) { updates.Add(1) }})
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			_, err := client.User.GetProfile(t.Context(), connect.NewRequest(&apiv1.GetProfileRequest{}))
			if err != nil {
				t.Errorf("profile retry failed: %v", err)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 || updates.Load() != 1 || client.GetRefreshToken() != "rotated" {
		t.Fatal("concurrent calls must share one rotation")
	}
}

func TestSessionFailureRequiresRevocation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		revoked bool
	}{
		{"temporary", connect.NewError(connect.CodeUnavailable, errors.New("offline")), false},
		{"limited", kxerr.ToConnect(kxerr.ErrRefreshRateLimited), false},
		{"invalid", kxerr.ToConnect(kxerr.ErrRefreshInvalid), true},
		{"reused", kxerr.ToConnect(kxerr.ErrRefreshReused), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := refreshServer(t, func() error { return tc.err })
			calls := 0
			client.SetCallbacks(RPCCallbacks{OnAuthFailed: func() { calls++ }})
			_, err := client.User.GetProfile(t.Context(), connect.NewRequest(&apiv1.GetProfileRequest{}))
			if ErrorCode(err) != CodeInvalidToken {
				t.Fatal("original rejection lost")
			}
			if (client.GetRefreshToken() == "") != tc.revoked || (client.GetAccessToken() == "") != tc.revoked || (calls == 1) != tc.revoked {
				t.Fatal("incorrect termination")
			}
		})
	}
}

func TestStaleRefreshCannotChangeNewAccount(t *testing.T) {
	for _, result := range []error{nil, kxerr.ToConnect(kxerr.ErrRefreshInvalid)} {
		start, resume, done := make(chan struct{}), make(chan struct{}), make(chan bool)
		c := refreshServer(t, func() error { close(start); <-resume; return result })
		go func() { done <- c.RefreshTokens(t.Context()) }()
		<-start
		c.SetTokens("different", "other")
		close(resume)
		if <-done || c.GetAccessToken() != "different" || c.GetRefreshToken() != "other" {
			t.Fatal("stale session modified a later sign-in")
		}
	}
}

func TestGatewayExpiryAndRevocationDiffer(t *testing.T) {
	for _, code := range []int32{CodeInvalidToken, CodeTokenExpired, CodeConnectionReplaced} {
		delivered := false
		w := NewWSClient("", NewTokenStore(), nil, WSCallbacks{OnError: func(*apiv1.GatewayErrorFrame) { delivered = true }})
		frame := &apiv1.GatewayErrorFrame{Fatal: true, Error: &sharedv1.ErrorDetail{ErrorCode: code}}
		err := w.dispatchFrame(&apiv1.ServerFrame{Type: apiv1.ServerFrameType_SERVER_FRAME_TYPE_ERROR, Payload: &apiv1.ServerFrame_Error{Error: frame}})
		if code == CodeConnectionReplaced {
			if !errors.Is(err, ErrFatal) || !delivered {
				t.Fatal("revocation did not reach the UI")
			}
		} else if !errors.Is(err, errWSAccessRejected) || delivered {
			t.Fatal("expired access must try refresh first")
		}
	}
}
