package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	tuinet "github.com/kerynex/kerynex-cli/internal/net"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
)

const safetyHelp = "Privacy & support   [Esc] back   [↑/↓] scroll\nreport MSG spam|abuse|fraud|unsafe|other [detail]\nshare MSG AGENT [file]  •  grants [before]  •  revoke ID\nsupport TEXT (private, no secrets)  •  cases [before]  •  delete-account  •  privacy"

type safetyPanel struct {
	input    textinput.Model
	conv     int64
	messages []string
	offset   int
	busy     bool
	deleting bool
	revoked  bool
	safetyStep
}
type safetyStep struct {
	note      string
	share     *api.GrantAgentAccessRequest
	challenge string
}
type safetyResult struct {
	session context.Context
	panel   *safetyPanel
	next    safetyStep
	deleted bool
}

func safeText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
}

func newSafety(chat ChatModel) *safetyPanel {
	p := &safetyPanel{input: textinput.New(), conv: chat.conversationID}
	p.input.CharLimit = 1100
	p.input.Focus()
	for i := len(chat.messages) - 1; i >= 0; i-- {
		m := chat.messages[i]
		if m.MessageID > 0 {
			p.messages = append(p.messages, fmt.Sprintf("MSG %d • sender %d • %.50s", m.MessageID, m.SenderID, safeText(m.Content)))
		}
	}
	return p
}

func (p *safetyPanel) view(w, h int) string {
	width := max(12, w-2)
	p.input.Width = max(8, width-4)
	style := lipgloss.NewStyle().Width(width)
	header := style.Render(safetyHelp)
	body := p.note
	if body == "" {
		body = fmt.Sprintf("Conversation %d • loaded messages\n%s", p.conv, strings.Join(p.messages, "\n"))
	}
	lines := strings.Split(style.Render(body), "\n")
	n := max(1, h-lipgloss.Height(header)-4)
	start := min(p.offset, max(0, len(lines)-n))
	return header + "\n\n" + strings.Join(lines[start:min(len(lines), start+n)], "\n") + "\n\n" + p.input.View()
}

func (m AppModel) safetyKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := m.safety
	if p.busy {
		return m, nil
	}
	switch key.String() {
	case "esc":
		if p.note != "" {
			m.safety = newSafety(m.chat)
		} else {
			m.safety = nil
		}
	case "up":
		p.offset = max(0, p.offset-1)
	case "down":
		p.offset = min(p.offset+1, len(p.messages)+len(p.note)+2)
	case "enter":
		line := strings.TrimSpace(p.input.Value())
		if line == "" {
			return m, nil
		}
		p.input.Reset()
		p.input.EchoMode = textinput.EchoNormal
		p.busy = true
		step, ctx, rpc, conv := p.safetyStep, m.ctx, m.rpc, p.conv
		p.deleting = step.challenge != ""
		p.safetyStep = safetyStep{note: "Working…"}
		p.offset = 0
		return m, func() tea.Msg {
			child, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			next, deleted, err := safetyRequest(child, rpc, conv, step, line)
			if err != nil {
				next = safetyStep{note: "Request failed (" + connect.CodeOf(err).String() + "). Check permissions and server version."}
				if d := tuinet.ExtractErrorDetail(err); d != nil {
					switch d.ErrorCode {
					case 9101:
						next.note = "Transfer or close your groups and remove owned Agents first."
					case 9102:
						next.note = "Request limit reached. Try later."
					case 9103:
						next.note = "Share only your own visible messages with a participating Agent."
					case 9104:
						next.note = "File permission required. Append file to the share command."
					}
				}
			}
			return safetyResult{ctx, p, next, deleted}
		}
	default:
		p.input, _ = p.input.Update(key)
	}
	return m, nil
}

func safetyRequest(ctx context.Context, r *tuinet.RPCClient, conv int64, step safetyStep, line string) (safetyStep, bool, error) {
	done := func(s string, e error) (safetyStep, bool, error) { return safetyStep{note: s}, false, e }
	invalid := func() (safetyStep, bool, error) { return done("Invalid input. Check the commands above.", nil) }
	if step.challenge != "" {
		if len(line) != 6 || strings.Trim(line, "0123456789") != "" {
			return done("Cancelled. Request a fresh code.", nil)
		}
		_, err := r.Safety.DeleteAccount(ctx, connect.NewRequest(&api.DeleteAccountRequest{Challenge: step.challenge, Code: line, Confirm: true}))
		return safetyStep{}, err == nil, err
	}
	if step.share != nil {
		if line != "SHARE" {
			return done("Cancelled.", nil)
		}
		res, e := r.Safety.GrantAgentAccess(ctx, connect.NewRequest(step.share))
		if e != nil {
			return done("", e)
		}
		return done(fmt.Sprintf("Grant %d created. Use revoke ID to stop access.", res.Msg.Grant.GrantId), nil)
	}
	args := strings.Fields(line)
	if len(args) == 0 {
		return invalid()
	}
	id := func(i int) int64 {
		if len(args) <= i {
			return 0
		}
		n, e := strconv.ParseInt(args[i], 10, 64)
		if e != nil {
			return 0
		}
		return n
	}
	n := id(1)
	switch args[0] {
	case "privacy":
		return safetyStep{note: "Your server can read messages. The default service processes data in mainland China, including for users abroad. Tencent Enterprise Mail delivers verification email. Agents may send shared data to external providers. For default service privacy and private help, visit https://kerynex.codectn.com/docs/service and https://kerynex.codectn.com/help. Use your own operator for other servers."}, false, nil
	case "report":
		if len(args) < 3 || n <= 0 || conv <= 0 {
			return invalid()
		}
		res, e := r.Safety.ReportMessage(ctx, connect.NewRequest(&api.ReportMessageRequest{ConversationId: conv, MessageId: n, Reason: args[2], Detail: strings.Join(args[3:], " ")}))
		if e != nil {
			return done("", e)
		}
		return done(fmt.Sprintf("Report #%d. Use cases to check replies.", res.Msg.Receipt.CaseId), nil)
	case "support":
		if len(args) < 2 {
			return invalid()
		}
		res, e := r.Safety.ContactSupport(ctx, connect.NewRequest(&api.ContactSupportRequest{Detail: strings.TrimSpace(strings.TrimPrefix(line, "support"))}))
		if e != nil {
			return done("", e)
		}
		return done(fmt.Sprintf("Request #%d. Use cases to check replies.", res.Msg.Receipt.CaseId), nil)
	case "cases", "grants":
		if len(args) > 2 || len(args) == 2 && n <= 0 {
			return invalid()
		}
		var rows []string
		if args[0] == "cases" {
			res, e := r.Safety.ListCases(ctx, connect.NewRequest(&api.ListCasesRequest{BeforeId: n}))
			if e != nil {
				return done("", e)
			}
			for _, v := range res.Msg.Cases {
				rows = append(rows, fmt.Sprintf("#%d %s • %s %s", v.CaseId, safeText(v.Reason), safeText(v.Status), safeText(v.Response)))
			}
		} else {
			res, e := r.Safety.ListAgentGrants(ctx, connect.NewRequest(&api.ListAgentGrantsRequest{BeforeId: n}))
			if e != nil {
				return done("", e)
			}
			for _, v := range res.Msg.Grants {
				rows = append(rows, fmt.Sprintf("#%d Agent %d • chat %d MSG %d file=%t until %s", v.GrantId, v.AgentId, v.ConversationId, v.MessageId, v.IncludeAttachment, time.UnixMilli(v.ExpiresAt).Format(time.RFC3339)))
			}
		}
		if len(rows) == 0 {
			return done("No entries.", nil)
		}
		return done(strings.Join(rows, "\n"), nil)
	case "revoke":
		if len(args) != 2 || n <= 0 {
			return invalid()
		}
		_, e := r.Safety.RevokeAgentAccess(ctx, connect.NewRequest(&api.RevokeAgentAccessRequest{GrantId: n}))
		return done("Revocation processed.", e)
	case "share":
		a := id(2)
		if len(args) < 3 || len(args) > 4 || len(args) == 4 && args[3] != "file" || conv <= 0 || n <= 0 || a <= 0 || a > 2147483647 {
			return invalid()
		}
		res, e := r.Agent.GetAgentInfo(ctx, connect.NewRequest(&api.GetAgentInfoRequest{AgentUserId: int32(a)}))
		if e != nil {
			return done("", e)
		}
		u := res.Msg.Agent.GetUser()
		if int64(u.GetUserId()) != a {
			return invalid()
		}
		req := &api.GrantAgentAccessRequest{ConversationId: conv, MessageId: n, AgentId: int32(a), TtlSeconds: 3600, IncludeAttachment: len(args) == 4}
		return safetyStep{share: req, note: fmt.Sprintf("Chat %d • MSG %d • file and thumbnail=%t\nAgent %s (%d), creator %d, 1 hour. External processing for a reply may leave copies. Revoking cannot erase copies. Type SHARE to allow.", conv, n, req.IncludeAttachment, safeText(u.GetNickname()), a, res.Msg.Agent.GetCreator().GetUserId())}, false, nil
	case "delete-account":
		if len(args) != 1 {
			return invalid()
		}
		res, e := r.Safety.RequestAccountDeletion(ctx, connect.NewRequest(&api.RequestAccountDeletionRequest{}))
		if e != nil {
			return done("", e)
		}
		return safetyStep{challenge: res.Msg.Challenge, note: "Permanently delete your profile, contacts, tasks and saved Agent preferences and sign out all devices. Deletion queues your messages and uploads for removal. Other devices, external copies and backups may retain data. Keep the receipt in the deletion notice to check cleanup on your service website. Enter the 6-digit verification code to confirm or Esc to cancel."}, false, nil
	}
	return invalid()
}
