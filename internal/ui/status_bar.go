package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type StatusBarModel struct {
	connState   connStatus
	nickname    string
	username    string
	unreadTotal int
	pendingReqs int
	width       int
	statusMsg   string
	help        help.Model
}

// connStatus represents the WebSocket connection state.
type connStatus int

const (
	connStatusOffline    connStatus = iota // Disconnected
	connStatusConnecting                   // Reconnecting...
	connStatusOnline                       // Connected
	connStatusAnomaly                      // Reconnect failed 5+ times
)

// Messages.
type ConnectionStatusMsg struct{ Connected bool }
type ReconnectAnomalyMsg struct{} // Sent after 5 consecutive reconnect failures.
type UnreadUpdateMsg struct{ Total int }
type PendingReqsUpdateMsg struct{ Count int }
type StatusTextMsg struct{ Text string }
type ClearStatusMsg struct{}

func NewStatusBarModel() StatusBarModel {
	h := help.New()
	h.Styles.ShortKey = HelpKeyStyle
	h.Styles.ShortDesc = HelpDescStyle
	h.Styles.ShortSeparator = HelpSepStyle
	return StatusBarModel{help: h}
}

// SetUser sets the display identity shown in the status bar.
func (m *StatusBarModel) SetUser(nickname, username string) {
	m.nickname = nickname
	m.username = username
}

func (m StatusBarModel) Init() tea.Cmd { return nil }

func (m StatusBarModel) Update(msg tea.Msg) (StatusBarModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case ConnectionStatusMsg:
		if msg.Connected {
			m.connState = connStatusOnline
		} else if m.connState == connStatusOnline {
			m.connState = connStatusConnecting
		}
	case ReconnectAnomalyMsg:
		m.connState = connStatusAnomaly
	case UnreadUpdateMsg:
		m.unreadTotal = msg.Total
	case PendingReqsUpdateMsg:
		m.pendingReqs = msg.Count
	case StatusTextMsg:
		m.statusMsg = msg.Text
	case ClearStatusMsg:
		m.statusMsg = ""
	}
	return m, nil
}

func (m StatusBarModel) View() string {
	// Left: connection indicator + nickname (@username).
	var connIndicator string
	switch m.connState {
	case connStatusOnline:
		connIndicator = SuccessStyle.Render(DotFilled)
	case connStatusConnecting:
		connIndicator = WarningStyle.Render(DotHalf)
	case connStatusAnomaly:
		connIndicator = ErrorStyle.Render(DotFilled) + " " + ErrorStyle.Render("anomaly")
	default:
		connIndicator = ErrorStyle.Render(DotFilled)
	}

	var identity string
	if m.nickname != "" {
		identity = lipgloss.NewStyle().Bold(true).Foreground(subtleColor).Render(m.nickname)
		if m.username != "" {
			identity += " " + FaintStyle.Render("@"+m.username)
		}
	}
	left := fmt.Sprintf(" %s %s", connIndicator, identity)

	// Right: pending requests badge + unread badge.
	var rightParts []string
	if m.statusMsg != "" {
		rightParts = append(rightParts, FaintStyle.Render(m.statusMsg))
	}
	if m.pendingReqs > 0 {
		badge := WarningStyle.Render(fmt.Sprintf(" %d pending ", m.pendingReqs))
		rightParts = append(rightParts, badge)
	}
	if m.unreadTotal > 0 {
		rightParts = append(rightParts, UnreadBadge.Render(fmt.Sprintf(" %d ", m.unreadTotal)))
	}
	right := strings.Join(rightParts, " ")

	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	gap := m.width - leftW - rightW
	if gap < 0 {
		right = ""
		if m.pendingReqs > 0 {
			right = WarningStyle.Render(fmt.Sprintf("%d pending", m.pendingReqs))
		}
		if m.unreadTotal > 0 {
			if right != "" {
				right += " "
			}
			right += UnreadBadge.Render(fmt.Sprintf(" %d ", m.unreadTotal))
		}
		rightW = lipgloss.Width(right)
		gap = m.width - leftW - rightW
		if gap < 0 {
			gap = 0
		}
	}

	bar := left + strings.Repeat(" ", gap) + right
	sep := DimStyle.Render(strings.Repeat("─", m.width))
	return sep + "\n" + lipgloss.NewStyle().Width(m.width).Foreground(subtleColor).Render(bar)
}

// HelpView renders context-sensitive keyboard shortcut hints.
func (m StatusBarModel) HelpView(page appPage, sidebarFocused bool) string {
	var bindings []key.Binding

	switch page {
	case pageLogin:
		bindings = []key.Binding{
			key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "confirm")),
			key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "switch method")),
			key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
		}
	case pageMain:
		if sidebarFocused {
			bindings = []key.Binding{
				key.NewBinding(key.WithKeys("j/k"), key.WithHelp("j/k", "navigate")),
				key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open")),
				key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "chat")),
				key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "contacts")),
				key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
				key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "profile")),
			}
		} else {
			bindings = []key.Binding{
				key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "send")),
				key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "sidebar")),
				key.NewBinding(key.WithKeys("pgup/dn"), key.WithHelp("pgup/dn", "scroll")),
			}
		}
	case pageContacts:
		bindings = []key.Binding{
			key.NewBinding(key.WithKeys("j/k"), key.WithHelp("j/k", "navigate")),
			key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
			key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "pending")),
			key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
		}
	case pageSearch:
		bindings = []key.Binding{
			key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "mode")),
			key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "search/add")),
			key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
		}
	case pageGroupInfo:
		bindings = []key.Binding{
			key.NewBinding(key.WithKeys("j/k"), key.WithHelp("j/k", "navigate")),
			key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "leave")),
			key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
		}
	case pageProfile:
		bindings = []key.Binding{
			key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "devices")),
			key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "nickname")),
			key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "signature")),
			key.NewBinding(key.WithKeys("u"), key.WithHelp("u", "username")),
			key.NewBinding(key.WithKeys("L"), key.WithHelp("L", "logout")),
			key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
		}
	}

	if len(bindings) == 0 {
		return ""
	}

	var parts []string
	for _, b := range bindings {
		k := b.Help().Key
		d := b.Help().Desc
		parts = append(parts,
			HelpKeyStyle.Render(k)+" "+HelpDescStyle.Render(d))
	}
	return HelpSepStyle.Render(strings.Join(parts, "  "+DimStyle.Render(BulletPoint)+"  "))
}
