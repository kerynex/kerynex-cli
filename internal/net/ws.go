package net

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
	"google.golang.org/protobuf/proto"
)

const (
	heartbeatInterval = 30 * time.Second
	authTimeout       = 30 * time.Second
	maxReconnectDelay = 60 * time.Second
	missedPongLimit   = 3
	writeTimeout      = 10 * time.Second

	// reconnectNotifyThreshold is the number of consecutive reconnect
	// failures after which the UI is notified of a connection anomaly.
	reconnectNotifyThreshold = 5
)

// ErrFatal indicates a non-recoverable gateway error (e.g. CONNECTION_REPLACED).
// Callers can check with errors.Is(err, ErrFatal).
var ErrFatal = errors.New("fatal gateway error")

var errWSAccessRejected = errors.New("gateway rejected access token")

func rejectedAccess(code int32) bool {
	return code == CodeInvalidToken || code == CodeTokenExpired
}

// WSCallbacks defines event handlers for WebSocket events.
// Injected at construction time to avoid race conditions.
type WSCallbacks struct {
	OnUpdate     func(*apiv1.Update)
	OnError      func(*apiv1.GatewayErrorFrame)
	OnConnect    func()
	OnDisconnect func()
}

// WSClient manages the WebSocket long connection to Gateway.
type WSClient struct {
	mu        sync.Mutex
	url       string
	discovery *RPCClient

	tokenProvider TokenProvider
	deviceInfo    *apiv1.DeviceInput
	cb            WSCallbacks

	conn      *websocket.Conn
	cancel    context.CancelFunc
	running   bool
	connected bool

	missedPongs int
	lastPong    time.Time

	reqID atomic.Int64
}

// NewWSClient creates a WSClient with callback injection.
func NewWSClient(url string, tp TokenProvider, deviceInfo *apiv1.DeviceInput, cb WSCallbacks) *WSClient {
	return &WSClient{
		url:           url,
		tokenProvider: tp,
		deviceInfo:    deviceInfo,
		cb:            cb,
	}
}

// NewSession isolates the next sign-in from the previous reconnect loop.
func (w *WSClient) NewSession() *WSClient {
	w.mu.Lock()
	defer w.mu.Unlock()
	next := NewWSClient(w.url, w.tokenProvider, w.deviceInfo, WSCallbacks{})
	next.discovery = w.discovery
	return next
}

// SetCallbacks updates the event callbacks. Safe to call before Connect;
// must not be called concurrently with an active connection.
func (w *WSClient) SetCallbacks(cb WSCallbacks) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cb = cb
}

// SetDiscovery enables endpoint recovery after an offline start or failed dial.
func (w *WSClient) SetDiscovery(rpc *RPCClient) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.discovery = rpc
}

func (w *WSClient) endpoint(ctx context.Context) (string, error) {
	w.mu.Lock()
	cached, rpc := w.url, w.discovery
	w.mu.Unlock()
	if cached != "" {
		return cached, nil
	}
	if rpc == nil {
		return "", errors.New("gateway discovery unavailable")
	}
	target, _, err := rpc.Discover(ctx)
	if err != nil {
		return "", err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	w.url = target
	return target, nil
}

// Connect starts the WebSocket connection loop with automatic reconnection.
// Blocking — call in a goroutine.
func (w *WSClient) Connect(ctx context.Context) {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return
	}
	w.running = true
	w.mu.Unlock()

	defer func() {
		w.mu.Lock()
		w.running = false
		w.mu.Unlock()
	}()

	var attempt int
	for {
		if ctx.Err() != nil {
			return
		}

		access := w.tokenProvider.GetAccessToken()
		err := w.connectOnce(ctx, access)
		if errors.Is(err, errWSAccessRejected) && ctx.Err() == nil && access == w.tokenProvider.GetAccessToken() {
			// Both the handshake and a heartbeat can observe an expired session.
			// Only the refresh RPC can distinguish expiry from revocation.
			w.tokenProvider.RefreshTokens(ctx)
		}
		if ctx.Err() != nil {
			return
		}

		// Fatal errors must not be retried.
		if errors.Is(err, ErrFatal) {
			slog.Error("ws fatal error, stopping reconnect", "error", err)
			return
		}

		// If the connection was established (markConnected was called),
		// reset the backoff counter since the last attempt succeeded.
		w.mu.Lock()
		wasConnected := w.connected
		w.mu.Unlock()

		w.markDisconnected()

		if wasConnected {
			// Connection was live — reset backoff on next attempt.
			attempt = 0
		}

		if err != nil {
			slog.Warn("ws disconnected", "error", err, "attempt", attempt+1)
		}
		attempt++

		// Notify UI after consecutive failures exceed threshold.
		if attempt >= reconnectNotifyThreshold && w.cb.OnError != nil {
			w.cb.OnError(&apiv1.GatewayErrorFrame{
				Error: &sharedv1.ErrorDetail{
					ErrorName: "CONNECTION_ANOMALY",
				},
				Fatal: false,
			})
		}

		// Exponential backoff: 1s, 2s, 4s, ..., capped at 60s.
		delay := time.Duration(math.Min(
			float64(time.Second)*math.Pow(2, float64(attempt-1)),
			float64(maxReconnectDelay),
		))
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// Close gracefully shuts down the WebSocket connection.
func (w *WSClient) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
	if w.conn != nil {
		if err := w.conn.Close(websocket.StatusNormalClosure, "bye"); err != nil {
			slog.Debug("ws close error", "error", err)
		}
		w.conn = nil
	}
	w.connected = false
	w.running = false
}

// connectOnce establishes a single WebSocket connection, authenticates,
// and runs the read loop until disconnection or error.
func (w *WSClient) connectOnce(parentCtx context.Context, access string) error {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	w.mu.Lock()
	w.cancel = cancel
	w.mu.Unlock()
	wsURL, err := w.endpoint(ctx)
	if err != nil {
		return fmt.Errorf("discover gateway: %w", err)
	}

	conn, resp, err := websocket.Dial(ctx, wsURL, nil)
	if resp != nil && resp.Body != nil {
		if closeErr := resp.Body.Close(); closeErr != nil {
			slog.Debug("ws close dial response body", "error", closeErr)
		}
	}
	if err != nil {
		// Resolve again on the next backoff tick, including after host changes.
		w.mu.Lock()
		if w.discovery != nil && w.url == wsURL && ctx.Err() == nil {
			w.url = ""
		}
		w.mu.Unlock()
		slog.Warn("ws dial failed", "error", err)
		return fmt.Errorf("dial: %w", err)
	}
	slog.Info("ws connected", "url", wsURL)

	w.mu.Lock()
	w.conn = conn
	w.mu.Unlock()

	defer func() {
		if closeErr := conn.Close(websocket.StatusNormalClosure, ""); closeErr != nil {
			slog.Debug("ws deferred close error", "error", closeErr)
		}
		w.mu.Lock()
		w.conn = nil
		w.mu.Unlock()
	}()

	// Authenticate.
	if err := w.authenticate(ctx, conn, access); err != nil {
		return fmt.Errorf("auth: %w", err)
	}

	w.markConnected()

	// Start heartbeat goroutine.
	go w.heartbeatLoop(ctx, conn)

	// Read loop — dispatch frames until error.
	return w.readLoop(ctx, conn)
}

// authenticate sends an AUTH_REQUEST and waits for AUTH_RESPONSE.
func (w *WSClient) authenticate(ctx context.Context, conn *websocket.Conn, access string) error {
	authCtx, cancel := context.WithTimeout(ctx, authTimeout)
	defer cancel()

	frame := &apiv1.ClientFrame{
		RequestId: w.reqID.Add(1),
		Type:      apiv1.ClientFrameType_CLIENT_FRAME_TYPE_AUTH_REQUEST,
		Payload: &apiv1.ClientFrame_AuthRequest{
			AuthRequest: &apiv1.AuthRequest{
				Token:      access,
				DeviceInfo: w.deviceInfo,
			},
		},
	}

	data, err := proto.Marshal(frame)
	if err != nil {
		return fmt.Errorf("marshal auth frame: %w", err)
	}

	slog.Debug("ws send auth_request")

	if err := conn.Write(authCtx, websocket.MessageBinary, data); err != nil {
		slog.Warn("ws auth write failed", "error", err)
		return fmt.Errorf("write auth: %w", err)
	}

	_, respData, err := conn.Read(authCtx)
	if err != nil {
		slog.Warn("ws auth read failed", "error", err)
		return fmt.Errorf("read auth response: %w", err)
	}

	var resp apiv1.ServerFrame
	if err := proto.Unmarshal(respData, &resp); err != nil {
		return fmt.Errorf("unmarshal auth response: %w", err)
	}

	authResp := resp.GetAuthResponse()
	if authResp == nil || !authResp.GetSuccess() {
		if rejectedAccess(authResp.GetError().GetErrorCode()) {
			return errWSAccessRejected
		}
		msg := "auth failed"
		if authResp != nil && authResp.GetError() != nil {
			if m, ok := authResp.GetError().GetMetadata()["message"]; ok && m != "" {
				msg = m
			} else if authResp.GetError().GetErrorName() != "" {
				msg = authResp.GetError().GetErrorName()
			}
		}
		slog.Warn("ws auth failed", "message", msg)
		return fmt.Errorf("%s", msg)
	}

	slog.Info("ws auth success", "user_id", authResp.GetUserId())

	w.mu.Lock()
	w.missedPongs = 0
	w.lastPong = time.Now()
	w.mu.Unlock()

	return nil
}

// readLoop reads and dispatches server frames until an error occurs.
func (w *WSClient) readLoop(ctx context.Context, conn *websocket.Conn) error {
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			slog.Debug("ws read error", "error", err)
			return fmt.Errorf("read: %w", err)
		}

		var frame apiv1.ServerFrame
		if err := proto.Unmarshal(data, &frame); err != nil {
			slog.Warn("ws unmarshal server frame failed", "error", err)
			continue
		}

		if err := w.dispatchFrame(&frame); err != nil {
			return err
		}
	}
}

// dispatchFrame routes a ServerFrame to the appropriate callback.
func (w *WSClient) dispatchFrame(frame *apiv1.ServerFrame) error {
	switch frame.GetType() {
	case apiv1.ServerFrameType_SERVER_FRAME_TYPE_UPDATE:
		if w.cb.OnUpdate != nil && frame.GetUpdate() != nil {
			slog.Debug("ws recv update")
			w.cb.OnUpdate(frame.GetUpdate())
		}

	case apiv1.ServerFrameType_SERVER_FRAME_TYPE_ERROR:
		ef := frame.GetError()
		if ef == nil {
			return nil
		}
		if ef.GetFatal() && rejectedAccess(ef.GetError().GetErrorCode()) {
			return errWSAccessRejected
		}
		slog.Warn("ws recv error", "fatal", ef.GetFatal())
		if w.cb.OnError != nil {
			w.cb.OnError(ef)
		}
		if ef.GetFatal() {
			errName := ""
			if ef.GetError() != nil {
				errName = ef.GetError().GetErrorName()
			}
			return fmt.Errorf("%w: %s", ErrFatal, errName)
		}

	case apiv1.ServerFrameType_SERVER_FRAME_TYPE_HEARTBEAT_PONG:
		slog.Debug("ws recv pong")
		w.mu.Lock()
		w.missedPongs = 0
		w.lastPong = time.Now()
		w.mu.Unlock()

	case apiv1.ServerFrameType_SERVER_FRAME_TYPE_AUTH_RESPONSE:
		// Unexpected auth response after initial handshake — ignore.
		slog.Debug("ws recv unexpected auth_response, ignoring")

	default:
		slog.Warn("ws recv unknown frame type", "type", frame.GetType())
	}

	return nil
}

// markConnected transitions to connected state and fires OnConnect.
func (w *WSClient) markConnected() {
	w.mu.Lock()
	already := w.connected
	w.connected = true
	w.mu.Unlock()
	if !already && w.cb.OnConnect != nil {
		w.cb.OnConnect()
	}
}

// markDisconnected transitions to disconnected state and fires OnDisconnect.
func (w *WSClient) markDisconnected() {
	w.mu.Lock()
	wasConnected := w.connected
	w.connected = false
	w.mu.Unlock()
	if wasConnected && w.cb.OnDisconnect != nil {
		w.cb.OnDisconnect()
	}
}

// heartbeatLoop sends periodic HEARTBEAT_PING frames and monitors pong responses.
func (w *WSClient) heartbeatLoop(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.mu.Lock()
			w.missedPongs++
			missed := w.missedPongs
			w.mu.Unlock()

			if missed > missedPongLimit {
				slog.Warn("ws missed pong limit exceeded, closing connection", "missed", missed)
				if err := conn.Close(websocket.StatusGoingAway, "pong timeout"); err != nil {
					slog.Debug("ws close on pong timeout error", "error", err)
				}
				return
			}

			reqID := w.reqID.Add(1)
			frame := &apiv1.ClientFrame{
				RequestId: reqID,
				Type:      apiv1.ClientFrameType_CLIENT_FRAME_TYPE_HEARTBEAT_PING,
				Payload: &apiv1.ClientFrame_HeartbeatPing{
					HeartbeatPing: &apiv1.HeartbeatPing{},
				},
			}
			data, err := proto.Marshal(frame)
			if err != nil {
				slog.Warn("ws marshal heartbeat frame failed", "error", err)
				continue
			}

			writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
			err = conn.Write(writeCtx, websocket.MessageBinary, data)
			cancel()
			if err != nil {
				slog.Debug("ws heartbeat send failed", "error", err)
			} else {
				slog.Debug("ws send ping", "req_id", reqID)
			}
		}
	}
}
