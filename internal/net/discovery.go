package net

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/config"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
)

// Discover uses the public configuration endpoint without session credentials.
// Do not mutate the login screen from a background reconnect.
func (c *RPCClient) Discover(ctx context.Context) (string, config.LoginOptions, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	resp, err := NewPlainAuthClient(c.baseURL).GetClientConfig(ctx, connect.NewRequest(&apiv1.GetClientConfigRequest{}))
	if err != nil {
		return "", config.LoginOptions{}, err
	}
	login := resp.Msg.GetLogin()
	opts := config.LoginOptions{
		PasswordOnly: config.PasswordOnly(resp.Header().Get("Kerynex-Disabled-Features")),
		EmailOnly:    login.GetEmailEnabled() && !login.GetPhoneEnabled(),
		PhoneOnly:    login.GetPhoneEnabled() && !login.GetEmailEnabled(),
	}
	endpoint := resp.Msg.GetGateway().GetWsUrl()
	if err := config.ValidateGateway(c.baseURL, endpoint); err != nil {
		return "", opts, err
	}
	return endpoint, opts, nil
}
