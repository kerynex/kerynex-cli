package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"time"

	"connectrpc.com/connect"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
)

// A cursor belongs to a user, not a conversation. Advance over filtered
// events too, without publishing private account or contact changes.
func (o *messageOptions) watch(ctx context.Context, syncClient apiv1connect.SyncServiceClient, out, diag io.Writer) error {
	retry := time.Second
	for ctx.Err() == nil {
		res, err := syncClient.GetDifference(ctx, connect.NewRequest(&api.GetDifferenceRequest{Sn: o.sn}))
		delay := time.Second
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			switch connect.CodeOf(err) {
			case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeResourceExhausted:
				if o.once {
					return rpcError(err)
				}
				// Spread reconnects after an outage without shortening the initial backoff.
				delay = min(30*time.Second, retry+rand.N(retry/4))
				retry = min(30*time.Second, retry*2)
				fmt.Fprintf(diag, "message sync interrupted; retrying in %s\n", delay)
			default:
				return rpcError(err)
			}
		} else {
			retry = time.Second
			if err := o.consume(res.Msg, out); err != nil {
				return err
			}
			if res.Msg.HasMore {
				continue
			}
			if o.once {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
	return nil
}

func (o *messageOptions) consume(page *api.GetDifferenceResponse, out io.Writer) error {
	if page.UpdateTooLong {
		return errors.New("cursor expired; capture a new cursor and resync history")
	}
	last := o.sn
	for _, u := range page.Updates {
		if u.GetSn() <= last {
			continue
		}
		if u.Sn != last+1 {
			return errors.New("sync gap; resume from last written sn")
		}
		last = u.Sn
	}
	if last != page.Sn || (page.HasMore && last == o.sn) {
		return errors.New("inconsistent sync cursor")
	}
	for _, u := range page.Updates {
		if u.GetSn() <= o.sn {
			continue
		}
		m := u.GetMessageEnvelope()
		if m != nil && (o.conversation == 0 || m.ConversationId == o.conversation) {
			if err := writeJSON(out, u); err != nil {
				return err
			}
		} else if u.Sn == page.Sn {
			if err := json.NewEncoder(out).Encode(map[string]int32{"sn": u.Sn}); err != nil {
				return err
			}
		}
		o.sn = u.Sn
	}
	return nil
}
