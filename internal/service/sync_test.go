package service

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/net"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
)

type groupDirectoryStub struct {
	apiv1connect.GroupServiceClient
	code connect.Code
}

func (g groupDirectoryStub) ListGroups(context.Context, *connect.Request[apiv1.ListGroupsRequest]) (*connect.Response[apiv1.ListGroupsResponse], error) {
	return nil, connect.NewError(g.code, errors.New("directory unavailable"))
}

func TestOptionalGroupDirectory(t *testing.T) {
	for _, code := range []connect.Code{connect.CodeUnimplemented, connect.CodeUnauthenticated, connect.CodeUnavailable} {
		s := NewSyncEngine(&net.RPCClient{Group: groupDirectoryStub{code: code}}, nil)
		if err := s.fetchGroups(context.Background()); (err == nil) != (code == connect.CodeUnimplemented) {
			t.Fatalf("code %v: %v", code, err)
		}
	}
}
