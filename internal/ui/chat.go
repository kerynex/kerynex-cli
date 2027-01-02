package ui

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/kerynex/kerynex-cli/internal/store"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

type ChatModel struct {
	typingLabel      string
	receipts         map[int64]string
	threadRoot       int64
	threadMore       bool
	threadOldest     int64
	threadHasRoot    bool
	threadReady      bool
	entryRead        int64
	returnCount      int
	entryLast        int64
	returnOffset     int
	returnBottom     bool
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
	ReplyTo        int64
	ConversationID int64
	Text           string
}
type LoadHistoryMsg struct {
	Root           int64
	epoch          uint64
	ConversationID int64
	BeforeMsgID    int64
}
type MessagesLoadedMsg struct {
	More           bool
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

func (m *ChatModel) setTerminalSize(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	h := ContentHeight(height)
	if IsCompact(width) {
		h += 2
	}
	m.SetSize(ChatWidth(width), h)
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
	m.threadRoot = 0
	m.entryLast = conv.LastMessageID
	m.entryRead = conv.LastReadMessageID
	m.conversationID = conv.ConversationID
	m.conversationType = int32(conv.ConversationType) //nolint:gosec // G115: ConversationType is 0-2, safe
	m.peerUserID = conv.PeerUserID
	m.groupID = conv.GroupID
	m.messages = nil
	m.input.Reset()
	m.inputRows = 1
	m.input.SetHeight(1)
	if m.height > 0 {
		m.viewport.Height = ChatContentHeight(m.height, m.inputRows)
	}

	msgs, _ := m.db.GetMessages(context.Background(), conv.ConversationID, 0, 50)
	reverseMessages(msgs)
	m.messages = msgs
	m.stickBottom = true
	m.updateViewport()
	if conv.LastReadMessageID > 0 && conv.LastReadMessageID < conv.LastMessageID {
		m.positionAfter(conv.LastReadMessageID)
	}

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
	if msg.ConversationID != m.conversationID || !m.inView(msg) {
		return
	}
	for _, existing := range m.messages {
		if existing.MessageID == msg.MessageID {
			return
		}
	}
	m.messages = append(m.messages, msg)
	m.updateViewport()
}

func (m *ChatModel) ReloadMessages() {
	if m.conversationID == 0 {
		return
	}
	limit := max(50, len(m.messages))
	if m.threadRoot > 0 {
		if !m.threadReady {
			return
		}
		msgs, err := m.db.ThreadMessages(context.Background(), m.conversationID, m.threadRoot, m.threadOldest, m.threadHasRoot)
		if err == nil {
			reverseMessages(msgs)
			m.messages = msgs
			m.updateViewport()
		}
		return
	}
	msgs, _ := m.db.GetMessages(context.Background(), m.conversationID, 0, limit)
	reverseMessages(msgs)
	m.messages = msgs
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
		m.setTerminalSize(msg.Width, msg.Height)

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
				draft := text
				parent := m.threadRoot
				command, rest, _ := strings.Cut(text, " ")
				switch command {
				case "/thread", "/reply":
					raw, body, _ := strings.Cut(strings.TrimSpace(rest), " ")
					id, err := strconv.ParseInt(raw, 10, 64)
					if err != nil || id <= 0 || (command == "/reply" && strings.TrimSpace(body) == "") {
						return m, notice("Use /thread ID or /reply ID text")
					}
					var target *store.Message
					for _, row := range m.messages {
						if row.MessageID == id {
							target = row
							break
						}
					}
					if target == nil {
						return m, notice("Load the target message first (PgUp)")
					}
					if command == "/thread" {
						root := target.ThreadRootID
						if root == 0 {
							if target.ReplyToMsgID != 0 {
								return m, notice("Missing thread root. Refresh history.")
							}
							root = id
						}
						cmd := m.openThread(root)
						return m, cmd
					}
					if m.threadRoot > 0 && !m.inView(target) {
						return m, notice("Target is outside the current thread")
					}
					parent, text = id, strings.TrimSpace(body)
				case "/back":
					if m.threadRoot == 0 {
						return m, notice("Already in the conversation")
					}
					m.threadRoot = 0
					m.historyEpoch++
					m.loadingHistory = false
					m.stickBottom = m.returnBottom
					rows, _ := m.db.GetMessages(context.Background(), m.conversationID, 0, max(50, m.returnCount))
					reverseMessages(rows)
					m.messages = rows
					m.updateViewport()
					if !m.stickBottom {
						m.viewport.SetYOffset(m.returnOffset)
					}
					return m, nil
				}
				if m.threadRoot > 0 && (!m.threadReady || parent == m.threadRoot && !m.threadHasRoot) {
					m.input.SetValue(text)
					return m, notice("Select a visible reply with /reply ID text")
				}
				if parent > 0 {
					for _, row := range m.messages {
						if row.MessageID == parent && row.MsgType == int(sharedv1.MessageType_MESSAGE_TYPE_RECALLED) {
							m.input.SetValue(draft)
							m.adjustInputHeight()
							return m, notice("Message recalled. Select another reply target")
						}
					}
				}
				m.stickBottom = true
				m.updateViewport()
				return m, func() tea.Msg {
					return SendMessageMsg{
						ConversationID: m.conversationID,
						Text:           text, ReplyTo: parent,
					}
				}
			}
			return m, nil
		case "pgup":
			m.stickBottom = false
			m.viewport.PageUp()
			if m.viewport.AtTop() && len(m.messages) > 0 && !m.loadingHistory {
				if m.threadRoot > 0 && !m.threadMore {
					return m, nil
				}
				oldestID := m.messages[0].MessageID
				if oldestID == m.threadRoot && len(m.messages) > 1 {
					oldestID = m.messages[1].MessageID
				}
				m.loadingHistory = true
				m.updateViewport()
				return m, tea.Batch(m.loadingSpinner.Tick, func() tea.Msg {
					return LoadHistoryMsg{epoch: m.historyEpoch, Root: m.threadRoot,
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
		m.threadMore = msg.More
		if m.threadRoot > 0 {
			m.threadReady = true
			for _, row := range msg.Messages {
				if row.ConversationID != m.conversationID {
					continue
				}
				if row.MessageID == m.threadRoot {
					m.threadHasRoot = true
				}
				if row.ThreadRootID == m.threadRoot && (m.threadOldest == 0 || row.MessageID < m.threadOldest) {
					m.threadOldest = row.MessageID
				}
			}
		}
		wasEmpty := len(m.messages) == 0
		seen := make(map[int64]bool, len(m.messages))
		for _, current := range m.messages {
			seen[current.MessageID] = true
		}
		older := make([]*store.Message, 0, len(msg.Messages))
		for _, sm := range msg.Messages {
			if sm.ConversationID != m.conversationID || !m.inView(sm) || seen[sm.MessageID] {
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
		if wasEmpty && m.threadRoot == 0 && m.entryRead > 0 && m.entryLast > m.entryRead {
			m.positionAfter(m.entryRead)
		}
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
	if m.typingLabel != "" {
		convName += " · " + m.typingLabel
	}
	if m.threadRoot > 0 {
		convName = fmt.Sprintf("Thread #%d · %s  /reply ID text · /back", m.threadRoot, convName)
	} else if m.width >= 54 {
		convName += "  /thread ID · /reply ID text"
	}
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
		if msg.MessageID > 0 {
			prefix := fmt.Sprintf("#%d", msg.MessageID)
			if msg.ReplyToMsgID > 0 {
				prefix += fmt.Sprintf(" ↪ #%d", msg.ReplyToMsgID)
				if msg.ThreadRootID > 0 && m.threadRoot == 0 && msg.ThreadRootID != msg.ReplyToMsgID {
					prefix += fmt.Sprintf(" · thread #%d", msg.ThreadRootID)
				}
			}
			content = prefix + "  " + content
		}

		var suffix string
		switch msg.SendState {
		case store.SendStateSending:
			suffix += " ◌"
		case store.SendStateFailed:
			suffix += " ✗"
		case store.SendStateSent:
			if isSelf {
				suffix += m.receipts[msg.MessageID]
			}
		}
		if msg.Edited && msg.MsgType != int(sharedv1.MessageType_MESSAGE_TYPE_RECALLED) {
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

func notice(text string) tea.Cmd {
	return func() tea.Msg { return StatusTextMsg{Text: text} }
}

func (m ChatModel) inView(row *store.Message) bool {
	return m.threadRoot == 0 || row.MessageID == m.threadRoot || row.ThreadRootID == m.threadRoot
}

func (m *ChatModel) openThread(root int64) tea.Cmd {
	if m.threadRoot == 0 {
		m.returnCount = len(m.messages)
		m.returnOffset, m.returnBottom = m.viewport.YOffset, m.stickBottom
	}
	m.threadReady, m.threadHasRoot, m.threadMore, m.threadOldest = false, false, false, 0
	m.threadRoot = root
	m.historyEpoch++
	m.loadingHistory, m.stickBottom = true, true
	m.messages = nil
	m.updateViewport()
	request := LoadHistoryMsg{Root: root, ConversationID: m.conversationID, epoch: m.historyEpoch}
	return func() tea.Msg { return request }
}

func (m *ChatModel) positionAfter(last int64) {
	for i, row := range m.messages {
		if row.MessageID <= last {
			continue
		}
		m.stickBottom = false
		offset := 0
		if i > 0 {
			prefix := *m
			prefix.messages = m.messages[:i]
			offset = strings.Count(strings.TrimRight(prefix.renderMessages(), "\n"), "\n")
		}
		m.viewport.SetYOffset(offset)
		break
	}
}
