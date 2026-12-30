package service

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/net"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
)

type historyCapture struct {
	apiv1connect.MessageServiceClient
	request *apiv1.GetMessageHistoryRequest
}

func (c *historyCapture) GetMessageHistory(_ context.Context, req *connect.Request[apiv1.GetMessageHistoryRequest]) (*connect.Response[apiv1.GetMessageHistoryResponse], error) {
	c.request = req.Msg
	return connect.NewResponse(&apiv1.GetMessageHistoryResponse{}), nil
}

func TestHistoryCursor(t *testing.T) {
	capture := &historyCapture{}
	svc := NewMessageService(&net.RPCClient{Message: capture}, nil, 1)
	for _, cursor := range []int64{0, 100} {
		if _, err := svc.GetHistory(t.Context(), 1, cursor, 30); err != nil {
			t.Fatal(err)
		}
		if (capture.request.BeforeMessageId != nil) != (cursor > 0) || capture.request.GetBeforeMessageId() != cursor {
			t.Fatalf("incorrect history cursor for %d", cursor)
		}
	}
}
