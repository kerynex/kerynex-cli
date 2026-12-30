package ui

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/kerynex/kerynex-cli/internal/store"
)

// conversationItem wraps a store.Conversation to implement list.Item.
type conversationItem struct {
	conv           *store.Conversation
	displayName    string
	messagePreview string // last message text preview
}

func (i conversationItem) FilterValue() string { return i.displayName }
func (i conversationItem) Title() string       { return i.displayName }
func (i conversationItem) Description() string {
	return formatTime(i.conv.LastMessageTime)
}

// conversationDelegate renders conversation items in the sidebar list.
type conversationDelegate struct{}

func (d conversationDelegate) Height() int                             { return 2 }
func (d conversationDelegate) Spacing() int                            { return 0 }
func (d conversationDelegate) Update(_ tea.Msg, _ *list.Model) tea.Cmd { return nil }

func (d conversationDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	ci, ok := item.(conversationItem)
	if !ok {
		return
	}

	conv := ci.conv
	name := ci.displayName
	timeStr := formatTime(conv.LastMessageTime)
	unread := conv.UnreadCount()
	isSelected := index == m.Index()
	width := m.Width()

	// --- Line 1: [accent] name ... time [badge] ---
	prefix := "  "
	if isSelected {
		prefix = SidebarAccentBar.Render(BorderThick) + " "
	}
	prefixW := lipgloss.Width(prefix)

	// Right side: time + optional badge.
	var rightParts []string
	if timeStr != "" {
		rightParts = append(rightParts, TimeStyle.Render(timeStr))
	}
	if unread > 0 {
		rightParts = append(rightParts, UnreadBadge.Render(fmt.Sprintf("%d", unread)))
	}
	right := strings.Join(rightParts, " ")
	rightW := lipgloss.Width(right)

	nameAvail := width - prefixW - rightW - 1
	if nameAvail < 4 {
		nameAvail = 4
	}
	nameStr := truncate(name, nameAvail)

	var styledName string
	switch {
	case unread > 0:
		styledName = ConvNameBoldStyle.Render(nameStr)
	case conv.IsMuted:
		styledName = MuteIndicatorStyle.Render(nameStr)
	default:
		styledName = ConvNameStyle.Render(nameStr)
	}

	nameW := lipgloss.Width(nameStr)
	gap := nameAvail - nameW
	if gap < 0 {
		gap = 0
	}
	line1 := prefix + styledName + strings.Repeat(" ", gap) + " " + right

	// --- Line 2: [indent] preview (with sender for group) ---
	preview := ci.messagePreview
	if conv.IsMuted && preview == "" {
		preview = FaintStyle.Render("muted")
	}
	previewAvail := width - 3
	if previewAvail < 4 {
		previewAvail = 4
	}
	line2 := "   " + FaintStyle.Render(truncate(preview, previewAvail))

	content := line1 + "\n" + line2
	if isSelected {
		_, _ = fmt.Fprint(w, lipgloss.NewStyle(). //nolint:errcheck // list delegate render
								Background(bgHover).
								Width(width).
								Render(content))
	} else {
		_, _ = fmt.Fprint(w, lipgloss.NewStyle().Width(width).Render(content)) //nolint:errcheck // list delegate render
	}
}

type SidebarModel struct {
	list          list.Model
	conversations []*store.Conversation
	db            *store.Store
	userID        int32
	width, height int
	focused       bool
}

type ConversationSelectedMsg struct {
	Conversation *store.Conversation
}

func NewSidebarModel(db *store.Store, userID int32) SidebarModel {
	delegate := conversationDelegate{}
	l := list.New(nil, delegate, 30, 20)
	l.Title = "Conversations"
	l.KeyMap.Quit.SetKeys("q")
	l.SetShowHelp(false)
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetFilteringEnabled(true)
	l.SetStatusBarItemName("chat", "chats")
	l.Styles.Title = TitleStyle
	l.Styles.NoItems = EmptyStateStyle

	return SidebarModel{
		list:    l,
		db:      db,
		userID:  userID,
		focused: true,
	}
}

func (m *SidebarModel) SetFocused(f bool) { m.focused = f }
func (m *SidebarModel) Focused() bool     { return m.focused }
func (m *SidebarModel) SetSize(w, h int) {
	m.width = w
	m.height = h
	m.list.SetSize(w, h)
}

func (m *SidebarModel) Refresh() {
	ctx := context.Background()
	convs, err := m.db.ListConversations(ctx)
	if err != nil {
		slog.Warn("refresh conversations", "error", err)
	}
	m.conversations = convs

	items := make([]list.Item, len(convs))
	for i, c := range convs {
		var preview string
		if msgs, err := m.db.GetMessages(ctx, c.ConversationID, 0, 1); err == nil && len(msgs) > 0 {
			msg := msgs[0]
			content := msg.Content
			content = strings.ReplaceAll(content, "**", "")
			content = strings.ReplaceAll(content, "__", "")
			content = strings.ReplaceAll(content, "`", "")
			content = strings.ReplaceAll(content, "#", "")
			content = strings.ReplaceAll(content, "\n", " ")

			var sender string
			if msg.SenderID == m.userID {
				sender = "You"
			} else {
				sender = m.db.GetDisplayName(ctx, msg.SenderID)
			}
			preview = sender + ": " + content
		}
		items[i] = conversationItem{
			conv:           c,
			displayName:    m.getDisplayName(c),
			messagePreview: preview,
		}
	}
	m.list.SetItems(items)
}

func (m SidebarModel) SelectedConversation() *store.Conversation {
	item := m.list.SelectedItem()
	if item == nil {
		return nil
	}
	if ci, ok := item.(conversationItem); ok {
		return ci.conv
	}
	return nil
}

func (m SidebarModel) Init() tea.Cmd { return nil }

func (m SidebarModel) Update(msg tea.Msg) (SidebarModel, tea.Cmd) {
	if !m.focused {
		return m, nil
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = SidebarWidth(msg.Width)
		m.height = msg.Height - 2
		m.list.SetSize(m.width, m.height)

	case tea.KeyMsg:
		// Don't intercept keys when list is filtering.
		if m.list.FilterState() == list.Filtering {
			break
		}
		switch msg.String() {
		case "enter":
			if conv := m.SelectedConversation(); conv != nil {
				return m, func() tea.Msg {
					return ConversationSelectedMsg{Conversation: conv}
				}
			}
		}
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m SidebarModel) View() string {
	return m.list.View()
}

func (m SidebarModel) getDisplayName(conv *store.Conversation) string {
	ctx := context.Background()
	if conv.ConversationType == 2 {
		return m.db.GetGroupDisplayName(ctx, conv.GroupID)
	}
	return m.db.GetDisplayName(ctx, conv.PeerUserID)
}

func truncate(s string, maxLen int) string {
	if maxLen < 4 {
		maxLen = 4
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen-1]) + Ellipsis
}

func formatTime(unixMs int64) string {
	if unixMs == 0 {
		return ""
	}
	t := time.UnixMilli(unixMs)
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	return t.Format("01/02")
}
