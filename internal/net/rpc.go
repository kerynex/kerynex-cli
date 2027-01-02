package net

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
)

// TokenProvider abstracts token access for the auth transport.
type TokenProvider interface {
	GetAccessToken() string
	GetRefreshToken() string
	SetTokens(access, refresh string)
	// RefreshTokens calls AuthService.RefreshToken RPC.
	// Returns true if refresh succeeded.
	RefreshTokens(ctx context.Context) bool
}

// RPCCallbacks holds lifecycle callbacks for token events.
// Injected at construction time to avoid race conditions.
type RPCCallbacks struct {
	OnTokenRefreshed func(access, refresh string)
	OnAuthFailed     func()
}

// RPCClient wraps all Connect RPC service clients with automatic token
// injection and refresh. Aligns with proto/api/v1/ service definitions.
type RPCClient struct {
	sessionMu  sync.Mutex
	refreshMu  sync.Mutex
	generation uint64
	baseURL    string
	tp         TokenProvider
	cb         RPCCallbacks

	Auth         apiv1connect.AuthServiceClient
	User         apiv1connect.UserServiceClient
	Contact      apiv1connect.ContactServiceClient
	Activity     apiv1connect.ActivityServiceClient
	Conversation apiv1connect.ConversationServiceClient
	Safety       apiv1connect.SafetyServiceClient
	Message      apiv1connect.MessageServiceClient
	Group        apiv1connect.GroupServiceClient
	Media        apiv1connect.MediaServiceClient
	Push         apiv1connect.PushServiceClient
	Sync         apiv1connect.SyncServiceClient
	Agent        apiv1connect.AgentServiceClient
}

// TokenStore is a thread-safe in-memory TokenProvider.
type TokenStore struct {
	mu           sync.RWMutex
	accessToken  string
	refreshToken string
	refreshFn    func(ctx context.Context) bool
}

func NewTokenStore() *TokenStore {
	return &TokenStore{}
}

func (s *TokenStore) GetAccessToken() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.accessToken
}

func (s *TokenStore) GetRefreshToken() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.refreshToken
}

func (s *TokenStore) SetTokens(access, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accessToken = access
	s.refreshToken = refresh
}

// RefreshTokens delegates to the configured refresh function.
func (s *TokenStore) RefreshTokens(ctx context.Context) bool {
	s.mu.RLock()
	fn := s.refreshFn
	s.mu.RUnlock()
	if fn == nil {
		return false
	}
	return fn(ctx)
}

// SetRefreshFunc sets the function used by RefreshTokens.
// Called after RPCClient construction to wire the refresh logic.
func (s *TokenStore) SetRefreshFunc(fn func(ctx context.Context) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshFn = fn
}

// NewRPCClient creates an RPCClient with token injection and auto-refresh.
func NewRPCClient(baseURL string, tp TokenProvider, cb RPCCallbacks) *RPCClient {
	c := &RPCClient{baseURL: baseURL, tp: tp, cb: cb}
	httpClient := &http.Client{
		Transport: &authTransport{
			base:   http.DefaultTransport,
			client: c,
		},
	}

	opts := []connect.ClientOption{
		connect.WithInterceptors(newLoggingInterceptor()),
	}

	c.Auth = apiv1connect.NewAuthServiceClient(httpClient, baseURL, opts...)
	c.User = apiv1connect.NewUserServiceClient(httpClient, baseURL, opts...)
	c.Contact = apiv1connect.NewContactServiceClient(httpClient, baseURL, opts...)
	c.Activity = apiv1connect.NewActivityServiceClient(httpClient, baseURL, opts...)
	c.Conversation = apiv1connect.NewConversationServiceClient(httpClient, baseURL, opts...)
	c.Safety = apiv1connect.NewSafetyServiceClient(httpClient, baseURL, opts...)
	c.Message = apiv1connect.NewMessageServiceClient(httpClient, baseURL, opts...)
	c.Group = apiv1connect.NewGroupServiceClient(httpClient, baseURL, opts...)
	c.Media = apiv1connect.NewMediaServiceClient(httpClient, baseURL, opts...)
	c.Push = apiv1connect.NewPushServiceClient(httpClient, baseURL, opts...)
	c.Sync = apiv1connect.NewSyncServiceClient(httpClient, baseURL, opts...)
	c.Agent = apiv1connect.NewAgentServiceClient(httpClient, baseURL, opts...)

	// Wire refresh logic into TokenStore if applicable.
	if ts, ok := tp.(*TokenStore); ok {
		ts.SetRefreshFunc(c.RefreshTokens)
	}

	return c
}

// SetCallbacks updates the lifecycle callbacks. This allows callers to
// configure callbacks after construction (e.g., after login when the
// identity key is known).
func (c *RPCClient) SetCallbacks(cb RPCCallbacks) {
	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	c.cb = cb
}

// SetTokens delegates to the underlying TokenProvider.
func (c *RPCClient) SetTokens(access, refresh string) {
	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	c.generation++
	c.tp.SetTokens(access, refresh)
}

// GetAccessToken delegates to the underlying TokenProvider.
func (c *RPCClient) GetAccessToken() string {
	return c.tp.GetAccessToken()
}

// GetRefreshToken delegates to the underlying TokenProvider.
func (c *RPCClient) GetRefreshToken() string {
	return c.tp.GetRefreshToken()
}

// NewPlainAuthClient creates an AuthServiceClient without auth transport,
// used for token refresh to avoid recursive auth injection.
func NewPlainAuthClient(baseURL string) apiv1connect.AuthServiceClient {
	return apiv1connect.NewAuthServiceClient(http.DefaultClient, baseURL)
}

// RefreshTokens attempts to refresh the access token using the plain
// auth client. Returns true on success.
func (c *RPCClient) RefreshTokens(ctx context.Context) bool {
	token, generation := c.session()
	return c.refresh(ctx, token, generation)
}

func (c *RPCClient) session() (string, uint64) {
	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	return c.tp.GetAccessToken(), c.generation
}

// One refresh per expired token. A late response must never rotate or
// invalidate the credentials of a different sign-in.
func (c *RPCClient) refresh(ctx context.Context, access string, generation uint64) bool {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.sessionMu.Lock()
	current, rt := c.tp.GetAccessToken(), c.tp.GetRefreshToken()
	valid := generation == c.generation
	c.sessionMu.Unlock()
	if !valid || ctx.Err() != nil || rt == "" {
		return false
	}
	if current != access {
		return current != ""
	}
	resp, err := NewPlainAuthClient(c.baseURL).RefreshToken(ctx, connect.NewRequest(&apiv1.RefreshTokenRequest{RefreshToken: rt}))
	c.sessionMu.Lock()
	if c.generation != generation || c.tp.GetRefreshToken() != rt {
		c.sessionMu.Unlock()
		return false
	}
	if err != nil {
		code := ErrorCode(err)
		if code != CodeRefreshInvalid && code != CodeRefreshReused {
			c.sessionMu.Unlock()
			return false
		}
		c.tp.SetTokens("", "")
		c.generation++
		failed := c.cb.OnAuthFailed
		c.sessionMu.Unlock()
		if failed != nil {
			failed()
		}
		return false
	}
	defer c.sessionMu.Unlock()
	c.tp.SetTokens(resp.Msg.GetAccessToken(), resp.Msg.GetRefreshToken())
	if c.cb.OnTokenRefreshed != nil {
		c.cb.OnTokenRefreshed(resp.Msg.GetAccessToken(), resp.Msg.GetRefreshToken())
	}
	return true
}

// authTransport retries once with a refreshed token for the original session.
type authTransport struct {
	base   http.RoundTripper
	client *RPCClient
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	token, generation := t.client.session()
	if token == "" {
		return t.base.RoundTrip(req)
	}
	first := req.Clone(req.Context())
	first.Header.Set("Authorization", "Bearer "+token)
	var bodyBuf bytes.Buffer
	if req.Body != nil {
		_, err := io.Copy(&bodyBuf, req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("buffer request body: %w", err)
		}
		first.Body = io.NopCloser(bytes.NewReader(bodyBuf.Bytes()))
	}
	resp, err := t.base.RoundTrip(first)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || !t.client.refresh(req.Context(), token, generation) {
		// The caller still needs the original body to decode error details.
		return resp, err
	}
	fresh, active := t.client.session()
	if active != generation || fresh == "" {
		return resp, nil
	}
	_ = resp.Body.Close()
	retry := req.Clone(req.Context())
	retry.Header.Set("Authorization", "Bearer "+fresh)
	if req.Body != nil {
		retry.Body = io.NopCloser(bytes.NewReader(bodyBuf.Bytes()))
	}
	return t.base.RoundTrip(retry)
}

// ---------------------------------------------------------------------------
// Connect Interceptor — logs request/response as JSON at the protobuf layer.
// ---------------------------------------------------------------------------

// Log RPC metadata only. Authentication payloads and messages are private.
func newLoggingInterceptor() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			start := time.Now()
			resp, err := next(ctx, req)
			elapsed := time.Since(start).Milliseconds()
			if err != nil {
				slog.Warn("rpc", "procedure", req.Spec().Procedure, "code", connect.CodeOf(err), "elapsed_ms", elapsed)
			} else {
				slog.Debug("rpc", "procedure", req.Spec().Procedure, "elapsed_ms", elapsed)
			}
			return resp, err
		}
	}
}
