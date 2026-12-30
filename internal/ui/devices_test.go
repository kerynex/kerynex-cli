package ui

import (
	"context"
	"errors"
	"strings"
	"testing"

	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
)

type deviceStub struct {
	rows    []*apiv1.Device
	removed string
	err     error
}

func (s *deviceStub) ListDevices(context.Context) ([]*apiv1.Device, error) { return s.rows, s.err }
func (s *deviceStub) RemoveDevice(_ context.Context, id, sid string) error {
	s.removed = id + "/" + sid
	s.rows = s.rows[1:]
	return nil
}

func TestDevicePanelConfirmAndReload(t *testing.T) {
	ctx := t.Context()
	s := &deviceStub{rows: []*apiv1.Device{{DeviceId: "other", SessionId: "login", LoginAt: 2, DeviceName: "Remote"}, {DeviceId: "self", IsCurrent: true, LoginAt: 1}}}
	var p devicePanel
	p.apply(p.key(ctx, s, "d")().(deviceResult))
	p.key(ctx, s, "x")
	if p.confirming || !p.rows[0].IsCurrent {
		t.Fatal("current device must be pinned and protected")
	}
	p.key(ctx, s, "j")
	p.key(ctx, s, "x")
	p.key(ctx, s, "esc")
	if p.confirming || !p.active || s.removed != "" {
		t.Fatal("cancel failed")
	}
	p.key(ctx, s, "x")
	cmd := p.key(ctx, s, "y")
	if p.key(ctx, s, "y") != nil {
		t.Fatal("duplicate request")
	}
	p.apply(cmd().(deviceResult))
	if s.removed != "other/login" || len(p.rows) != 1 || p.cursor != 0 {
		t.Fatal("removal did not refresh list")
	}
}

func TestDevicePanelRejectsStaleSession(t *testing.T) {
	old := &apiv1.Device{DeviceId: "other", SessionId: "login", LoginAt: 2}
	for _, rows := range [][]*apiv1.Device{nil, {old, old}, {{DeviceId: "other", SessionId: "replacement", LoginAt: 2}}, {{DeviceId: "other", LoginAt: 2}}, {{DeviceId: "other", SessionId: "login", LoginAt: 3}}, {{DeviceId: "other", SessionId: "login", LoginAt: 2, IsCurrent: true}}} {
		s := &deviceStub{rows: rows}
		p := devicePanel{active: true, rows: []*apiv1.Device{old}, confirming: true}
		p.apply(p.key(t.Context(), s, "y")().(deviceResult))
		if s.removed != "" || !strings.Contains(p.status, "changed") {
			t.Fatal("unexpected removal")
		}
	}
}

func TestDevicePanelIgnoresOldResponseAndHidesPrivateFields(t *testing.T) {
	ctx := t.Context()
	s := &deviceStub{rows: []*apiv1.Device{{DeviceId: "secret", LoginIp: "secret", DeviceName: "A\n\x1b\u202eB"}}}
	var p devicePanel
	cmd := p.key(ctx, s, "d")
	p.key(ctx, s, "esc")
	retry := p.key(ctx, s, "d")
	p.apply(cmd().(deviceResult))
	if p.pending == nil || len(p.rows) != 0 {
		t.Fatal("stale response accepted")
	}
	p.apply(retry().(deviceResult))
	if strings.Contains(p.view(80, 10), "secret") || strings.ContainsAny(deviceName(p.rows[0]), "\n\x1b\u202e") {
		t.Fatal("unsafe metadata")
	}
	s.err = errors.New("secret")
	p.apply(p.key(ctx, s, "r")().(deviceResult))
	if len(p.rows) != 0 || strings.Contains(p.view(80, 10), "secret") {
		t.Fatal("failed refresh exposed data")
	}
}
