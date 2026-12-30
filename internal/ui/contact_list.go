package ui

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/kerynex/kerynex-cli/internal/store"
)

type contactPage int

const (
	contactPageList contactPage = iota
	contactPagePending
	contactPageSearch
)

// contactItem wraps a store.Contact to implement list.Item.
type contactItem struct {
	contact     *store.Contact
	displayName string
}

func (i contactItem) FilterValue() string { return i.displayName }
func (i contactItem) Title() string       { return i.displayName }
func (i contactItem) Description() string {
	if i.contact.Alias != "" {
		return i.contact.Alias
	}
	return ""
}

// pendingItem wraps a pending request to implement list.Item.
type pendingItem struct {
	request *store.PendingRequest
}

func (i pendingItem) FilterValue() string { return i.request.FromNickname }
func (i pendingItem) Title() string       { return i.request.FromNickname }
func (i pendingItem) Description() string { return i.request.Message }

// searchResultItem wraps a search result to implement list.Item.
type searchResultItem struct {
	result searchResult
}

func (i searchResultItem) FilterValue() string { return i.result.Nickname }
func (i searchResultItem) Title() string {
	tag := "👤"
	if i.result.IsAgent {
		tag = "🤖"
	}
	s := fmt.Sprintf("%s %s (@%s)", tag, i.result.Nickname, i.result.Username)
	if i.result.IsContact {
		s += " ✓"
	}
	return s
}
func (i searchResultItem) Description() string {
	if i.result.IsContact {
		return "Already a contact"
	}
	if i.result.IsAgent {
		return "Press Enter to add agent"
	}
	return "Press Enter to send friend request"
}

type searchResult struct {
	UserID    int32
	Nickname  string
	Username  string
	IsContact bool
	IsAgent   bool
}

// Messages.
type AcceptRequestCmd struct{ RequestID int64 }
type RejectRequestCmd struct{ RequestID int64 }
type SendFriendRequestCmd struct {
	UserID  int32
	Message string
}
type AddContactCmd struct {
	UserID int32
}
type ContactSelectedMsg struct {
	UserID int32
}

// contactDelegate renders contacts.
type contactDelegate struct{}

func (d contactDelegate) Height() int                             { return 1 }
func (d contactDelegate) Spacing() int                            { return 0 }
func (d contactDelegate) Update(_ tea.Msg, _ *list.Model) tea.Cmd { return nil }
func (d contactDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	isSelected := index == m.Index()
	var line string

	switch i := item.(type) {
	case contactItem:
		// Avatar initial.
		initial := "?"
		if len([]rune(i.displayName)) > 0 {
			initial = string([]rune(i.displayName)[:1])
		}
		avatar := AvatarStyle.Render(initial)

		name := i.displayName
		if i.contact.Alias != "" {
			name = fmt.Sprintf("%s (%s)", i.contact.Alias, i.displayName)
		}
		line = fmt.Sprintf("  %s %s", avatar, lipgloss.NewStyle().Foreground(subtleColor).Render(name))
	case pendingItem:
		avatar := AvatarStyle.Render("?")
		from := lipgloss.NewStyle().Foreground(subtleColor).Render(i.request.FromNickname)
		msg := DimStyle.Render(i.request.Message)
		line = fmt.Sprintf("  %s %s %s %s", avatar, from, DimStyle.Render(SepHorizontal), msg)
	case searchResultItem:
		tag := FaintStyle.Render("[user]")
		if i.result.IsAgent {
			tag = FaintStyle.Render("[agent]")
		}
		status := ""
		if i.result.IsContact {
			status = " " + SuccessStyle.Render(CheckMark)
		}
		name := lipgloss.NewStyle().Foreground(subtleColor).Render(i.result.Nickname)
		username := DimStyle.Render("@" + i.result.Username)
		line = fmt.Sprintf("  %s %s %s%s", tag, name, username, status)
	}

	if isSelected {
		_, _ = fmt.Fprint(w, SelectedStyle.Width(m.Width()).Render(line)) //nolint:errcheck // list delegate render
	} else {
		_, _ = fmt.Fprint(w, lipgloss.NewStyle().Width(m.Width()).Render(line)) //nolint:errcheck // list delegate render
	}
}

type ContactListModel struct {
	page          contactPage
	contactList   list.Model
	pendingList   list.Model
	searchList    list.Model
	searchInput   textinput.Model
	contacts      []*store.Contact
	pending       []*store.PendingRequest
	lookup        searchState
	db            *store.Store
	width, height int
	err           string
}

func NewContactListModel(db *store.Store) ContactListModel {
	si := textinput.New()
	si.Placeholder = "Search by username, phone, or email"
	si.CharLimit = 64

	delegate := contactDelegate{}
	cl := list.New(nil, delegate, 60, 20)
	cl.Title = "Contacts"
	cl.SetShowHelp(false)
	cl.SetShowStatusBar(false)
	cl.SetFilteringEnabled(true)
	cl.Styles.Title = TitleStyle
	cl.Styles.NoItems = EmptyStateStyle

	pl := list.New(nil, delegate, 60, 20)
	pl.Title = "Pending Requests"
	pl.SetShowHelp(false)
	pl.SetShowStatusBar(false)
	pl.SetFilteringEnabled(false)
	pl.Styles.Title = TitleStyle
	pl.Styles.NoItems = EmptyStateStyle

	sl := list.New(nil, delegate, 60, 20)
	sl.Title = "Search Results"
	sl.SetShowHelp(false)
	sl.SetShowStatusBar(false)
	sl.SetFilteringEnabled(false)
	sl.Styles.Title = TitleStyle
	sl.Styles.NoItems = EmptyStateStyle

	return ContactListModel{
		page:        contactPageList,
		contactList: cl,
		pendingList: pl,
		searchList:  sl,
		searchInput: si,
		db:          db,
	}
}

func (m *ContactListModel) Refresh() {
	ctx := context.Background()
	contacts, err := m.db.ListContacts(ctx)
	if err != nil {
		slog.Warn("refresh contacts", "error", err)
	}
	m.contacts = contacts

	pending, err := m.db.ListPendingRequests(ctx)
	if err != nil {
		slog.Warn("refresh pending requests", "error", err)
	}
	m.pending = pending

	items := make([]list.Item, len(m.contacts))
	for i, c := range m.contacts {
		items[i] = contactItem{
			contact:     c,
			displayName: m.db.GetDisplayName(ctx, c.UserID),
		}
	}
	m.contactList.SetItems(items)

	pitems := make([]list.Item, len(m.pending))
	for i, p := range m.pending {
		pitems[i] = pendingItem{request: p}
	}
	m.pendingList.SetItems(pitems)
}

func (m ContactListModel) Init() tea.Cmd { return nil }

func (m ContactListModel) Update(msg tea.Msg) (ContactListModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.contactList.SetSize(msg.Width, msg.Height-4)
		m.pendingList.SetSize(msg.Width, msg.Height-4)
		m.searchList.SetSize(msg.Width, msg.Height-8)

	case tea.KeyMsg:
		// Don't intercept when lists are filtering.
		filtering := false
		switch m.page {
		case contactPageList:
			filtering = m.contactList.FilterState() == list.Filtering
		case contactPagePending, contactPageSearch:
			// No filtering support on these pages.
		}

		if !filtering {
			switch msg.String() {
			case "esc":
				if m.page != contactPageList {
					m.page = contactPageList
					return m, nil
				}
			case "/":
				if m.page == contactPageList {
					m.page = contactPageSearch
					m.lookup = searchState{}
					m.searchList.SetItems(nil)
					m.searchInput.Focus()
					return m, textinput.Blink
				}
			case "p":
				if m.page == contactPageList {
					m.page = contactPagePending
					return m, nil
				}
			case "a":
				if m.page == contactPagePending {
					if item := m.pendingList.SelectedItem(); item != nil {
						if pi, ok := item.(pendingItem); ok {
							reqID := pi.request.RequestID
							return m, func() tea.Msg { return AcceptRequestCmd{RequestID: reqID} }
						}
					}
				}
			case "r":
				if m.page == contactPagePending {
					if item := m.pendingList.SelectedItem(); item != nil {
						if pi, ok := item.(pendingItem); ok {
							reqID := pi.request.RequestID
							return m, func() tea.Msg { return RejectRequestCmd{RequestID: reqID} }
						}
					}
				}
			case "tab":
				if m.page == contactPageSearch {
					m.searchList.SetItems(nil)
					m.lookup = searchState{}
					cmd := m.searchInput.Focus()
					return m, cmd
				}
			case "enter":
				if m.page == contactPageList {
					if item := m.contactList.SelectedItem(); item != nil {
						if ci, ok := item.(contactItem); ok {
							contact := ci.contact
							return m, func() tea.Msg {
								return ContactSelectedMsg{UserID: contact.UserID}
							}
						}
					}
				}
				if m.page == contactPageSearch {
					// If search input is focused with text, do search.
					query := strings.TrimSpace(m.searchInput.Value())
					if m.searchInput.Focused() {
						if query == "" {
							return m, nil
						}
						m.searchInput.Blur()
						m.searchList.SetItems(nil)
						cmd := m.lookup.start(&searchRequest{query: query})
						return m, cmd
					}
					// If search results exist, try to add friend.
					if item := m.searchList.SelectedItem(); item != nil {
						if sri, ok := item.(searchResultItem); ok {
							if sri.result.IsContact {
								return m, func() tea.Msg { return ContactSelectedMsg{UserID: sri.result.UserID} }
							}
							uid := sri.result.UserID
							if sri.result.IsAgent {
								return m, func() tea.Msg { return AddContactCmd{UserID: uid} }
							}
							return m, func() tea.Msg {
								return SendFriendRequestCmd{UserID: uid, Message: "Hi!"}
							}
						}
					}
				}
			}
		}

	case searchReply:
		if !m.lookup.accept(msg) {
			return m, nil
		}
		if len(msg.results) == 0 {
			cmd := m.searchInput.Focus()
			return m, cmd
		}
		items := make([]list.Item, len(msg.results))
		for i, r := range msg.results {
			items[i] = searchResultItem{result: r}
		}
		m.searchList.SetItems(items)
		m.searchList.Select(0)
		return m, nil
	}

	// Delegate to active list.
	var cmd tea.Cmd
	switch m.page {
	case contactPageList:
		m.contactList, cmd = m.contactList.Update(msg)
	case contactPagePending:
		m.pendingList, cmd = m.pendingList.Update(msg)
	case contactPageSearch:
		if m.searchInput.Focused() {
			before := m.searchInput.Value()
			m.searchInput, cmd = m.searchInput.Update(msg)
			if before != m.searchInput.Value() {
				m.lookup = searchState{}
			}
		} else {
			m.searchList, cmd = m.searchList.Update(msg)
		}
	}

	return m, cmd
}

func (m ContactListModel) View() string {
	var b strings.Builder

	switch m.page {
	case contactPageList:
		if len(m.pending) > 0 {
			pending := WarningStyle.Render(fmt.Sprintf("%d pending", len(m.pending)))
			b.WriteString("  " + HelpKeyStyle.Render("p") + " " + pending + "  " + HelpKeyStyle.Render("/") + " " + HelpDescStyle.Render("search") + "\n\n")
		} else {
			b.WriteString("  " + HelpKeyStyle.Render("/") + " " + HelpDescStyle.Render("search users") + "\n\n")
		}
		b.WriteString(m.contactList.View())

	case contactPagePending:
		b.WriteString("  " + HelpKeyStyle.Render("a") + " " + HelpDescStyle.Render("accept") + "  " + HelpKeyStyle.Render("r") + " " + HelpDescStyle.Render("reject") + "\n\n")
		b.WriteString(m.pendingList.View())

	case contactPageSearch:
		inputWidth := m.width - 6
		if inputWidth < 20 {
			inputWidth = 20
		}
		m.searchInput.Width = inputWidth
		b.WriteString(TitleStyle.Render("Search Users") + "\n\n")
		b.WriteString(InputStyle.Width(inputWidth+2).Render(m.searchInput.View()) + "\n\n")
		if m.lookup.hint != "" {
			b.WriteString(EmptyStateStyle.Render(m.lookup.hint))
		} else if !m.searchInput.Focused() {
			b.WriteString(m.searchList.View() + "\n[Tab] edit search")
		}
	}

	if m.err != "" {
		b.WriteString("\n" + ErrorStyle.Render(CrossMark+" "+m.err))
	}
	b.WriteString("\n" + FaintStyle.Render("[Esc] back"))
	return b.String()
}
