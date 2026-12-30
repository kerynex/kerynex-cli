package ui

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/kerynex/kerynex-cli/internal/store"
)

type ChatModel struct {
	conversationID   int64
	conversationType int32 // 1=private, 2=group
	peerUserID       int32
	groupID          int32
	messages         []*store.Message
	viewport         viewport.Model
	input            textarea.Model
	db               *store.Store
	width, height    int
	focused          bool
	userID           int32
	loadingSpinner   spinner.Model
	loadingHistory   bool
	historyEpoch     uint64
	inputRows        int
	mdRenderer       *glamour.TermRenderer
	stickBottom      bool // keep viewport scrolled to bottom
}

// Messages used to communicate with outer app.
type SendMessageMsg struct {
	ConversationID int64
	Text           string
}
type LoadHistoryMsg struct {
	epoch          uint64
	ConversationID int64
	BeforeMsgID    int64
}
type MessagesLoadedMsg struct {
	ConversationID int64
	epoch          uint64
	Messages       []*store.Message
}

func NewChatModel(db *store.Store, userID int32) ChatModel {
	ta := textarea.New()
	ta.Placeholder = "Type a message..."
	ta.ShowLineNumbers = false
	ta.SetHeight(1)
	ta.CharLimit = 4096
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.FocusedStyle.Base = lipgloss.NewStyle()

	vp := viewport.New(60, 20)
	// Disable all viewport key bindings — we handle scrolling explicitly
	// to avoid conflicts with the textarea input.
	vp.KeyMap.PageDown.SetEnabled(false)
	vp.KeyMap.PageUp.SetEnabled(false)
	vp.KeyMap.HalfPageUp.SetEnabled(false)
	vp.KeyMap.HalfPageDown.SetEnabled(false)
	vp.KeyMap.Up.SetEnabled(false)
	vp.KeyMap.Down.SetEnabled(false)

	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(primaryColor)

	md, _ := glamour.NewTermRenderer(
		glamour.WithAutoStyle(),
		glamour.WithWordWrap(56),
	)

	return ChatModel{
		input:          ta,
		viewport:       vp,
		db:             db,
		userID:         userID,
		loadingSpinner: s,
		inputRows:      1,
		mdRenderer:     md,
	}
}

func (m *ChatModel) SetFocused(f bool) {
	m.focused = f
	if f {
		m.input.Focus()
	} else {
		m.input.Blur()
	}
}

func (m ChatModel) ConversationID() int64 { return m.conversationID }

func (m ChatModel) LatestMessage() *store.Message {
	if len(m.messages) == 0 {
		return nil
	}
	return m.messages[len(m.messages)-1]
}

// displayName returns the current display name for the conversation,
// fetched from DB so it stays up-to-date with alias/nickname changes.
func (m ChatModel) displayName() string {
	if m.conversationType == 2 {
		return m.db.GetGroupDisplayName(context.Background(), m.groupID)
	}
	return m.db.GetDisplayName(context.Background(), m.peerUserID)
}

// MaxMessageID returns the largest message ID currently loaded, or 0 if empty.
func (m ChatModel) MaxMessageID() int64 {
	if len(m.messages) == 0 {
		return 0
	}
	maxID := m.messages[0].MessageID
	for _, msg := range m.messages[1:] {
		if msg.MessageID > maxID {
			maxID = msg.MessageID
		}
	}
	return maxID
}

func (m *ChatModel) SetSize(w, h int) {
	if w == m.width && h == m.height {
		return
	}
	m.width = w
	m.height = h
	m.viewport.Width = w
	m.viewport.Height = ChatContentHeight(h, m.inputRows)
	m.input.SetWidth(w - 2)

	mdWidth := w - 6
	if mdWidth < 20 {
		mdWidth = 20
	}
	m.mdRenderer, _ = glamour.NewTermRenderer(
		glamour.WithAutoStyle(),
		glamour.WithWordWrap(mdWidth),
	)

	// Re-render messages with the new width.
	m.updateViewport()
}

func (m *ChatModel) SetConversation(conv *store.Conversation) tea.Cmd {
	m.historyEpoch++
	m.loadingHistory = false
	m.conversationID = conv.ConversationID
	m.conversationType = int32(conv.ConversationType) //nolint:gosec // G115: ConversationType is 0-2, safe
	m.peerUserID = conv.PeerUserID
	m.groupID = conv.GroupID
	m.messages = nil
	m.input.Reset()
	m.inputRows = 1
	m.input.SetHeight(1)

	msgs, _ := m.db.GetMessages(context.Background(), conv.ConversationID, 0, 50)
	reverseMessages(msgs)
	m.messages = msgs
	m.stickBottom = true
	m.updateViewport()

	// A nonempty cache can still be behind the conversation watermark.
	if conv.LastMessageID > 0 && (len(msgs) == 0 || msgs[len(msgs)-1].MessageID < conv.LastMessageID) {
		m.loadingHistory = true
		convID, epoch := conv.ConversationID, m.historyEpoch
		return func() tea.Msg {
			return LoadHistoryMsg{ConversationID: convID, epoch: epoch}
		}
	}
	return nil
}

func (m *ChatModel) AddMessage(msg *store.Message) {
	if msg.ConversationID != m.conversationID {
		return
	}
	for _, existing := range m.messages {
		if existing.MessageID == msg.MessageID {
			return
		}
	}
	m.messages = append(m.messages, msg)
	m.stickBottom = true
	m.updateViewport()
}

func (m *ChatModel) ReloadMessages() {
	if m.conversationID == 0 {
		return
	}
	msgs, _ := m.db.GetMessages(context.Background(), m.conversationID, 0, 50)
	reverseMessages(msgs)
	m.messages = msgs
	m.stickBottom = true
	m.updateViewport()
}

func (m *ChatModel) updateViewport() {
	content := m.renderMessages()
	// Trim trailing blank lines so GotoBottom lands on the last message,
	// not on empty lines below it.
	content = strings.TrimRight(content, "\n")
	m.viewport.SetContent(content)
	if m.stickBottom {
		m.viewport.GotoBottom()
	}
}

func (m ChatModel) Init() tea.Cmd { return nil }

func (m ChatModel) Update(msg tea.Msg) (ChatModel, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		cw := ChatWidth(msg.Width)
		m.SetSize(cw, msg.Height-2)
		m.updateViewport()

	case tea.KeyMsg:
		if !m.focused {
			return m, nil
		}
		switch msg.String() {
		case "enter":
			if msg.Alt {
				break
			}
			text := strings.TrimSpace(m.input.Value())
			if text != "" && m.conversationID != 0 {
				m.input.Reset()
				m.adjustInputHeight()
				m.stickBottom = true
				m.updateViewport()
				return m, func() tea.Msg {
					return SendMessageMsg{
						ConversationID: m.conversationID,
						Text:           text,
					}
				}
			}
			return m, nil
		case "pgup":
			m.stickBottom = false
			m.viewport.PageUp()
			if m.viewport.AtTop() && len(m.messages) > 0 && !m.loadingHistory {
				m.loadingHistory = true
				m.updateViewport()
				oldestID := m.messages[0].MessageID
				return m, tea.Batch(m.loadingSpinner.Tick, func() tea.Msg {
					return LoadHistoryMsg{epoch: m.historyEpoch,
						ConversationID: m.conversationID,
						BeforeMsgID:    oldestID,
					}
				})
			}
			return m, nil
		case "pgdown":
			m.viewport.PageDown()
			if m.viewport.AtBottom() {
				m.stickBottom = true
			}
			return m, nil
		case "ctrl+u":
			m.stickBottom = false
			m.viewport.HalfPageUp()
			return m, nil
		case "ctrl+d":
			m.viewport.HalfPageDown()
			if m.viewport.AtBottom() {
				m.stickBottom = true
			}
			return m, nil
		}

	case MessagesLoadedMsg:
		if msg.ConversationID != m.conversationID || msg.epoch != m.historyEpoch || m.conversationID == 0 {
			return m, nil
		}
		seen := make(map[int64]bool, len(m.messages))
		for _, current := range m.messages {
			seen[current.MessageID] = true
		}
		older := make([]*store.Message, 0, len(msg.Messages))
		for _, sm := range msg.Messages {
			if sm.ConversationID != m.conversationID || seen[sm.MessageID] {
				continue
			}
			seen[sm.MessageID] = true
			older = append(older, sm)
			if err := m.db.InsertMessage(context.Background(), sm); err != nil {
				slog.Warn("insert history message", "error", err, "msg_id", sm.MessageID)
			}
		}
		m.loadingHistory = false
		m.messages = append(m.messages, older...)
		slices.SortFunc(m.messages, func(a, b *store.Message) int { return cmp.Compare(a.MessageID, b.MessageID) })
		m.updateViewport()
		return m, nil

	case spinner.TickMsg:
		if m.loadingHistory {
			var cmd tea.Cmd
			m.loadingSpinner, cmd = m.loadingSpinner.Update(msg)
			m.updateViewport()
			return m, cmd
		}
	}

	if m.focused {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		cmds = append(cmds, cmd)
		m.adjustInputHeight()
		m.viewport, _ = m.viewport.Update(msg)
	}

	return m, tea.Batch(cmds...)
}

func (m *ChatModel) adjustInputHeight() {
	lines := countVisualLines(m.input.Value(), m.width-2)
	newRows := ClampInputRows(lines)
	if newRows != m.inputRows {
		m.inputRows = newRows
		m.input.SetHeight(newRows)
		m.viewport.Height = ChatContentHeight(m.height, m.inputRows)
		m.updateViewport()
	}
}

// countVisualLines returns the number of visual lines the text occupies
// at the given width, accounting for both hard newlines and soft wrapping.
func countVisualLines(text string, width int) int {
	if width <= 0 {
		width = 40
	}
	total := 0
	for _, line := range strings.Split(text, "\n") {
		w := lipgloss.Width(line)
		if w == 0 {
			total++
			continue
		}
		total += (w-1)/width + 1
	}
	if total == 0 {
		total = 1
	}
	return total
}

func (m ChatModel) View() string {
	if m.conversationID == 0 {
		return lipgloss.NewStyle().
			Height(m.height).
			Foreground(faintColor).
			Render("\n  Select a conversation to start chatting")
	}

	var b strings.Builder

	// Header: fetch current display name from DB.
	convName := m.displayName()
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(primaryColor).Render(convName))
	b.WriteString("\n")
	b.WriteString(DimStyle.Render(strings.Repeat("─", m.width)))
	b.WriteString("\n")

	// Messages viewport.
	b.WriteString(m.viewport.View())
	b.WriteString("\n")

	// Separator.
	b.WriteString(DimStyle.Render(strings.Repeat("─", m.width)))
	b.WriteString("\n")

	// Input.
	b.WriteString(m.input.View())

	return b.String()
}

// reverseMessages reverses a slice of messages in place (DESC → ASC for rendering).
func reverseMessages(msgs []*store.Message) {
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
}

// renderMessages builds the plain-text message list.
func (m ChatModel) renderMessages() string {
	if len(m.messages) == 0 {
		return FaintStyle.Render("  No messages yet")
	}

	var b strings.Builder
	maxW := m.width - 4
	if maxW < 20 {
		maxW = 20
	}

	if m.loadingHistory {
		b.WriteString("  " + m.loadingSpinner.View() + " Loading...\n\n")
	}

	var lastDate string
	var lastSenderID int32
	var lastTime int64

	for _, msg := range m.messages {
		t := time.UnixMilli(msg.CreatedAt)
		dateStr := t.Format("2006-01-02")

		if dateStr != lastDate {
			label := "── " + dateStr + " ──"
			pad := (m.width - len(label)) / 2
			if pad < 0 {
				pad = 0
			}
			b.WriteString("\n" + strings.Repeat(" ", pad) + FaintStyle.Render(label) + "\n\n")
			lastDate = dateStr
			lastSenderID = 0
		}

		isSelf := msg.SenderID == m.userID
		senderName := "You"
		if !isSelf {
			senderName = m.db.GetDisplayName(context.Background(), msg.SenderID)
		}
		timeStr := t.Format("15:04")

		sameGroup := msg.SenderID == lastSenderID && (msg.CreatedAt-lastTime) < 5*60*1000

		if !sameGroup {
			var nameStyle lipgloss.Style
			if isSelf {
				nameStyle = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
			} else {
				nameStyle = lipgloss.NewStyle().Bold(true).Foreground(secondaryColor)
			}
			// Pad name to a minimum width so timestamps align across messages.
			const minNameWidth = 12
			displayName := senderName
			if lipgloss.Width(displayName) < minNameWidth {
				displayName += strings.Repeat(" ", minNameWidth-lipgloss.Width(displayName))
			}
			b.WriteString("  " + nameStyle.Render(displayName) + "  " + FaintStyle.Render(timeStr) + "\n")
		}

		lastSenderID = msg.SenderID
		lastTime = msg.CreatedAt

		content := m.formatContent(msg)

		var suffix string
		switch msg.SendState {
		case store.SendStateSending:
			suffix += " ◌"
		case store.SendStateFailed:
			suffix += " ✗"
		case store.SendStateSent:
			// No suffix for sent messages.
		}
		if msg.Edited {
			suffix += " (edited)"
		}

		if msg.MsgType == 6 && m.mdRenderer != nil {
			// Markdown message: render with glamour.
			rendered, err := m.mdRenderer.Render(content)
			if err == nil {
				rendered = strings.TrimRight(rendered, "\n")
				for _, line := range strings.Split(rendered, "\n") {
					b.WriteString("    " + line + "\n")
				}
				if suffix != "" {
					b.WriteString("    " + FaintStyle.Render(suffix) + "\n")
				}
			} else {
				// Fallback to plain text on render error.
				for _, line := range wrapText(content+suffix, maxW) {
					b.WriteString("    " + line + "\n")
				}
			}
		} else {
			for _, line := range wrapText(content+suffix, maxW) {
				b.WriteString("    " + line + "\n")
			}
		}

		if !sameGroup {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func (m ChatModel) formatContent(msg *store.Message) string {
	if msg.Content == "" {
		return fmt.Sprintf("[%s]", messageTypeName(msg.MsgType))
	}
	switch msg.MsgType {
	case 10:
		return "• " + msg.Content
	case 11:
		return "✗ " + msg.Content
	default:
		return msg.Content
	}
}

func wrapText(text string, maxWidth int) []string {
	if maxWidth <= 0 {
		maxWidth = 40
	}
	var result []string
	for _, paragraph := range strings.Split(text, "\n") {
		if paragraph == "" {
			result = append(result, "")
			continue
		}
		words := strings.Fields(paragraph)
		if len(words) == 0 {
			result = append(result, "")
			continue
		}
		line := words[0]
		for _, w := range words[1:] {
			if lipgloss.Width(line)+1+lipgloss.Width(w) > maxWidth {
				result = append(result, line)
				line = w
			} else {
				line += " " + w
			}
		}
		result = append(result, line)
	}
	return result
}

func messageTypeName(t int) string {
	switch t {
	case 1:
		return "Text"
	case 2:
		return "Image"
	case 3:
		return "Audio"
	case 4:
		return "Video"
	case 5:
		return "File"
	case 6:
		return "Markdown"
	case 7:
		return "Card"
	case 8:
		return "Stream"
	case 10:
		return "GroupEvent"
	case 11:
		return "Recall"
	default:
		return "Unknown"
	}
}
