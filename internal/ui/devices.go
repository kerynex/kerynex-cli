package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
)

type deviceService interface {
	ListDevices(context.Context) ([]*apiv1.Device, error)
	RemoveDevice(context.Context, string, string) error
}

type devicePanel struct {
	active, confirming bool
	rows               []*apiv1.Device
	cursor             int
	pending            *deviceRequest
	status             string
}

type deviceRequest struct{ target *apiv1.Device }
type deviceResult struct {
	request *deviceRequest
	rows    []*apiv1.Device
	status  string
}

func canRevoke(rows []*apiv1.Device, target *apiv1.Device) bool {
	if target.GetSessionId() == "" || target.GetDeviceId() == "" || target.GetIsCurrent() || target.GetLoginAt() <= 0 {
		return false
	}
	found := false
	for _, d := range rows {
		if d.GetDeviceId() != target.DeviceId {
			continue
		}
		if found || d.IsCurrent || d.SessionId != target.SessionId || d.LoginAt != target.LoginAt {
			return false
		}
		found = true
	}
	return found
}

func (p *devicePanel) fetch(ctx context.Context, svc deviceService, target *apiv1.Device) tea.Cmd {
	req := &deviceRequest{target: target}
	p.pending = req
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		failed := deviceResult{request: req, status: "Unable to update devices. Press r to refresh."}
		if ctx.Err() != nil {
			return failed
		}
		rows, err := svc.ListDevices(ctx)
		if err != nil || ctx.Err() != nil {
			return failed
		}
		status := ""
		if target != nil {
			if !canRevoke(rows, target) {
				status = "Session changed. Select the device again."
			} else {
				if err = svc.RemoveDevice(ctx, target.DeviceId, target.SessionId); err != nil {
					return failed
				}
				rows, err = svc.ListDevices(ctx)
				if err != nil {
					return failed
				}
				status = "Device removed."
			}
		}
		return deviceResult{req, rows, status}
	}
}

func (p *devicePanel) apply(r deviceResult) {
	if !p.active || p.pending == nil || r.request != p.pending {
		return
	}
	p.pending = nil
	p.rows = slices.Clone(r.rows)
	slices.SortStableFunc(p.rows, func(a, b *apiv1.Device) int {
		if a.GetIsCurrent() != b.GetIsCurrent() {
			if a.GetIsCurrent() {
				return -1
			}
			return 1
		}
		if a.GetLoginAt() > b.GetLoginAt() {
			return -1
		}
		if a.GetLoginAt() < b.GetLoginAt() {
			return 1
		}
		return 0
	})
	p.status = r.status
	p.cursor = 0
	if len(p.rows) == 0 && p.status == "" {
		p.status = "No devices found."
	}
}

func (p *devicePanel) key(ctx context.Context, svc deviceService, key string) tea.Cmd {
	if !p.active {
		if key != "d" {
			return nil
		}
		p.active = true
		return p.fetch(ctx, svc, nil)
	}
	if p.confirming {
		switch key {
		case "n", "esc":
			p.confirming = false
		case "y":
			p.confirming = false
			return p.fetch(ctx, svc, p.rows[p.cursor])
		}
		return nil
	}
	if key == "esc" {
		*p = devicePanel{}
		return nil
	}
	if p.pending != nil {
		return nil
	}
	switch key {
	case "up", "k":
		p.cursor = max(0, p.cursor-1)
	case "down", "j":
		if p.cursor+1 < len(p.rows) {
			p.cursor++
		}
	case "r":
		return p.fetch(ctx, svc, nil)
	case "x":
		if len(p.rows) > 0 && canRevoke(p.rows, p.rows[p.cursor]) {
			p.confirming = true
		}
	}
	return nil
}

func deviceName(d *apiv1.Device) string {
	for _, raw := range []string{d.GetDeviceName(), d.GetDeviceModel()} {
		clean := strings.TrimSpace(strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) {
				return ' '
			}
			return r
		}, raw))
		if clean != "" {
			return truncate(clean, 32)
		}
	}
	return "Unknown device"
}

func (p devicePanel) view(width, height int) string {
	lines := []string{"Signed-in devices"}
	count := max(1, height-6)
	start := max(0, p.cursor-count+1)
	for i := start; i < min(len(p.rows), start+count); i++ {
		row := p.rows[i]
		cursor := "  "
		if i == p.cursor {
			cursor = "> "
		}
		tag := "        "
		if row.GetIsCurrent() {
			tag = " [here] "
		}
		stamp := time.UnixMilli(row.GetLoginAt()).Local().Format("2006-01-02 15:04:05")
		lines = append(lines, cursor+tag+stamp+"  "+deviceName(row))
	}
	help := "j/k move   r refresh   x remove   esc back"
	switch {
	case p.confirming:
		help = fmt.Sprintf("Sign out the selected device? [y/n]  %s", deviceName(p.rows[p.cursor]))
	case p.pending != nil:
		help = "Updating devices...   esc back"
	case p.status != "":
		lines = append(lines, p.status)
	}
	lines = append(lines, help)
	style := lipgloss.NewStyle().MaxWidth(max(width-1, 1))
	for i, line := range lines {
		lines[i] = style.Render(line)
	}
	return strings.Join(lines, "\n")
}
