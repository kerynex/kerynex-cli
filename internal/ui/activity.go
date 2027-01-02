package ui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect"
	tea "github.com/charmbracelet/bubbletea"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	shared "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

type tuiActivity struct {
	blurred   bool
	typing    time.Time
	poll      time.Time
	readers   map[int32]*shared.TypingEvent
	confirmed int64
	request   int64
}
type tickActivity struct{ ctx context.Context }
type receiptResult struct {
	ctx           context.Context
	conv, version int64
	data          map[int64]string
	retryRead     bool
}

func activityTick(ctx context.Context) tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickActivity{ctx} })
}
func (m AppModel) foreground() bool {
	return !m.activity.blurred && m.page == pageMain && m.chat.focused && m.chat.conversationID > 0
}
func (m AppModel) typingCommand(active bool) tea.Cmd {
	if m.rpc == nil || m.rpc.Activity == nil || m.ctx == nil {
		return nil
	}
	q := &api.SetTypingRequest{ConversationId: m.chat.conversationID, ThreadRootId: m.chat.threadRoot, Active: active, Sequence: time.Now().UnixMicro()}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
		defer cancel()
		_, _ = m.rpc.Activity.SetTyping(ctx, connect.NewRequest(q))
		return nil
	}
}
func receiptText(group bool, r *api.MessageReceipt) string {
	if r.ReadCount > 0 {
		if group {
			return fmt.Sprintf(" · %d read", r.ReadCount)
		}
		return " ✓✓"
	}
	if r.Delivered {
		return " ✓"
	}
	return ""
}
func (m *AppModel) refreshActivity(now time.Time, force bool) tea.Cmd {
	if !m.foreground() || m.rpc == nil || m.rpc.Activity == nil || m.ctx == nil {
		return nil
	}
	conv := m.chat.conversationID
	latest := max(m.chat.entryLast, m.chat.MaxMessageID())
	if m.chat.threadRoot != 0 {
		latest = 0
	}
	read := int64(0)
	if latest > m.activity.confirmed {
		read = latest
		m.activity.confirmed = latest
	}
	if !force && read == 0 && now.Before(m.activity.poll) {
		return nil
	}
	m.activity.poll = now.Add(8 * time.Second)
	var ids []int64
	for i := len(m.chat.messages) - 1; i >= 0; i-- {
		row := m.chat.messages[i]
		if row.SenderID == m.userID && row.MessageID > 0 {
			ids = append(ids, row.MessageID)
		}
	}
	if len(ids) == 0 && read == 0 {
		return nil
	}
	m.activity.request++
	res := receiptResult{ctx: m.ctx, conv: conv, version: m.activity.request, data: map[int64]string{}}
	client := m.rpc.Activity
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(res.ctx, 6*time.Second)
		defer cancel()
		if read > 0 {
			_, err := client.ConfirmActivity(ctx, connect.NewRequest(&api.ConfirmActivityRequest{ConversationId: conv, ReadThrough: read}))
			res.retryRead = err != nil
		}
		for batch := range slices.Chunk(ids, 50) {
			v, err := client.GetReceipts(ctx, connect.NewRequest(&api.GetReceiptsRequest{ConversationId: conv, MessageIds: batch}))
			if err != nil {
				break
			}
			for _, r := range v.Msg.Receipts {
				res.data[r.MessageId] = receiptText(conv>>32 == 0, r)
			}
		}
		return res
	}
}
func (m AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	now := time.Now()
	var cmds []tea.Cmd
	force := false
	switch v := msg.(type) {
	case readerNotice:
		if v.ctx != m.ctx || v.chat != m.chat.conversationID || v.root != m.chat.threadRoot || !m.foreground() {
			return m, nil
		}
		return m, notice(v.text)
	case tea.KeyMsg:
		if m.foreground() && !v.Alt && v.String() == "enter" {
			fields := strings.Fields(m.chat.input.Value())
			if len(fields) > 0 && fields[0] == "/readers" {
				m.chat.input.Reset()
				m.chat.adjustInputHeight()
				return m, m.listReaders(fields[1:])
			}
		}
	case tea.BlurMsg:
		m.activity.blurred = true
	case tea.FocusMsg:
		m.activity.blurred = false
		if m.foreground() && m.msgSvc != nil {
			cmds = append(cmds, m.markCurrentChatRead())
		}
		force = true
	case tickActivity:
		if v.ctx != m.ctx || m.ctx.Err() != nil {
			return m, nil
		}
		cmds = append(cmds, activityTick(m.ctx))
	case receiptResult:
		if v.ctx == m.ctx && v.conv == m.chat.conversationID && v.version == m.activity.request {
			m.chat.receipts = v.data
			m.chat.updateViewport()
			if v.retryRead {
				m.activity.confirmed = 0
			}
		}
		return m, nil
	case wsUpdateMsg:
		n := v.update.GetNonSnUpdate()
		if e := n.GetTyping(); e != nil {
			if e.ConversationId == m.chat.conversationID && e.ThreadRootId == m.chat.threadRoot {
				if m.activity.readers == nil {
					m.activity.readers = map[int32]*shared.TypingEvent{}
				}
				if last := m.activity.readers[e.UserId]; last == nil || last.Revision < e.Revision {
					m.activity.readers[e.UserId] = e
				}
			}
			return m.withTyping(now), nil
		}
		if e := n.GetReceiptsChanged(); e != nil {
			if e.ConversationId == m.chat.conversationID {
				cmd := m.refreshActivity(now, true)
				return m, cmd
			}
			return m, nil
		}
	}
	before := m.chat.input.Value()
	var next tea.Model = m
	var cmd tea.Cmd
	if _, tick := msg.(tickActivity); !tick {
		next, cmd = m.update(msg)
	}
	n, ok := next.(AppModel)
	if !ok {
		return next, cmd
	}
	cmds = append(cmds, cmd)
	changed := m.chat.conversationID != n.chat.conversationID || m.chat.threadRoot != n.chat.threadRoot
	if changed || m.ctx != n.ctx {
		n.activity = tuiActivity{blurred: n.activity.blurred, request: m.activity.request + 1}
		n.chat.receipts = nil
		n.chat.typingLabel = ""
		force = true
	}
	text := n.chat.input.Value()
	if changed || !n.foreground() || strings.TrimSpace(text) == "" || strings.HasPrefix(text, "/") {
		if !m.activity.typing.IsZero() {
			cmds = append(cmds, m.typingCommand(false))
		}
		n.activity.typing = time.Time{}
	} else if text != before && now.Sub(n.activity.typing) >= 3*time.Second {
		if _, key := msg.(tea.KeyMsg); key {
			n.activity.typing = now
			cmds = append(cmds, n.typingCommand(true))
		}
	}
	switch msg.(type) {
	case MessagesLoadedMsg:
		cmds = append(cmds, n.refreshActivity(now, true))
	case tickActivity, tea.FocusMsg, wsUpdateMsg, syncCompleteMsg:
		cmds = append(cmds, n.refreshActivity(now, force))
	default:
		if force {
			cmds = append(cmds, n.refreshActivity(now, true))
		}
	}
	return n.withTyping(now), tea.Batch(cmds...)
}
func (m AppModel) withTyping(now time.Time) AppModel {
	var names []string
	for id, e := range m.activity.readers {
		if e.ExpiresAt > now.UnixMilli() {
			names = append(names, strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return -1
				}
				return r
			}, e.Name))
		}
		if e.Revision/1000 < now.UnixMilli()-30000 {
			delete(m.activity.readers, id)
		}
	}
	slices.Sort(names)
	m.chat.typingLabel = ""
	if len(names) > 0 {
		m.chat.typingLabel = strings.Join(names[:min(2, len(names))], ", ") + " typing…"
	}
	return m
}

type readerNotice struct {
	ctx        context.Context
	chat, root int64
	text       string
}

func (m AppModel) listReaders(args []string) tea.Cmd {
	const usage = "Use /readers ID [after-user-id]"
	if len(args) < 1 || len(args) > 2 || m.ctx == nil || m.rpc == nil || m.rpc.Activity == nil {
		return notice(usage)
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id <= 0 {
		return notice(usage)
	}
	var cursor int64
	if len(args) == 2 {
		cursor, err = strconv.ParseInt(args[1], 10, 32)
		if err != nil || cursor < 0 {
			return notice(usage)
		}
	}
	result := readerNotice{m.ctx, m.chat.conversationID, m.chat.threadRoot, "No shared readers"}
	client := m.rpc.Activity
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(result.ctx, 5*time.Second)
		defer cancel()
		data, e := client.GetReceipts(ctx, connect.NewRequest(&api.GetReceiptsRequest{ConversationId: result.chat, MessageIds: []int64{id}, ListForId: id, AfterUserId: int32(cursor)}))
		if e != nil {
			result.text = "Reader list unavailable"
			return result
		}
		var names []string
		for _, r := range data.Msg.Readers {
			name := strings.Map(func(c rune) rune {
				if unicode.IsControl(c) {
					return -1
				}
				return c
			}, r.Name)
			names = append(names, fmt.Sprintf("%s (#%d)", name, r.UserId))
		}
		if len(names) > 0 {
			result.text = strings.Join(names, ", ")
			if data.Msg.NextUserId > 0 {
				result.text = fmt.Sprintf("Next /readers %d %d · %s", id, data.Msg.NextUserId, result.text)
			}
		}
		return result
	}
}
