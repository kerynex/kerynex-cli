package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// SearchModel provides a standalone search page for users and agents.
type SearchModel struct {
	input         textinput.Model
	mode          searchMode
	results       []searchResult
	cursor        int
	browsing      bool // true = navigating results, false = typing in input
	width, height int
	lookup        searchState
	statusMsg     string // transient feedback (e.g. "Friend request sent")
}

type searchMode int

const (
	searchModeAll   searchMode = 0
	searchModeUser  searchMode = 1
	searchModeAgent searchMode = 2
)

// Each search page owns its latest request. A reply is relevant only while
// the same request is active, including when the user repeats a query.
type searchRequest struct {
	query       string
	accountType int32
	global      bool
}

type searchReply struct {
	request *searchRequest
	results []searchResult
	failed  bool
}

type searchState struct {
	active *searchRequest
	hint   string
}

func (s *searchState) start(req *searchRequest) tea.Cmd {
	s.active = req
	s.hint = "Searching..."
	return func() tea.Msg { return req }
}

func (s *searchState) accept(reply searchReply) bool {
	if s.active == nil || reply.request != s.active {
		return false
	}
	s.active = nil
	switch {
	case reply.failed:
		s.hint = "Search failed. Press Enter to retry."
	case len(reply.results) == 0:
		s.hint = "No matches. Try another query."
	default:
		s.hint = ""
	}
	return true
}

func (m *SearchModel) resetResults() {
	m.results = nil
	m.browsing = false
	m.cursor = 0
	m.statusMsg = ""
	m.lookup = searchState{}
	m.input.Focus()
}

func NewSearchModel() SearchModel {
	si := textinput.New()
	si.Placeholder = "Search users or agents..."
	si.CharLimit = 64
	si.Focus()

	return SearchModel{
		input: si,
		mode:  searchModeAll,
	}
}

func (m SearchModel) Init() tea.Cmd { return textinput.Blink }

func (m SearchModel) Update(msg tea.Msg) (SearchModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case tea.KeyMsg:
		switch msg.String() {
		case "tab":
			if m.browsing {
				// Switch back to input.
				m.browsing = false
				m.input.Focus()
				return m, textinput.Blink
			}
			// If we have results, switch to browsing them.
			if len(m.results) > 0 {
				m.browsing = true
				m.input.Blur()
				return m, nil
			}
			// Otherwise cycle search mode.
			m.mode = (m.mode + 1) % 3
			m.resetResults()
			m.updatePlaceholder()
			return m, nil
		case "shift+tab":
			// Cycle search mode.
			m.mode = (m.mode + 1) % 3
			m.resetResults()
			m.updatePlaceholder()
			return m, nil
		case "j", "down":
			if m.browsing && m.cursor < len(m.results)-1 {
				m.cursor++
			}
			if m.browsing {
				return m, nil
			}
		case "k", "up":
			if m.browsing && m.cursor > 0 {
				m.cursor--
			}
			if m.browsing {
				return m, nil
			}
		case "enter":
			if m.browsing {
				// Select result → add agent directly or send friend request.
				if m.cursor < len(m.results) {
					sr := m.results[m.cursor]
					if !sr.IsContact {
						if sr.IsAgent {
							return m, func() tea.Msg {
								return AddContactCmd{UserID: sr.UserID}
							}
						}
						return m, func() tea.Msg {
							return SendFriendRequestCmd{UserID: sr.UserID, Message: "Hi!"}
						}
					}
				}
				return m, nil
			}
			// Input mode → search.
			query := strings.TrimSpace(m.input.Value())
			if query != "" {
				accountType := int32(m.mode) //nolint:gosec // G115: searchMode is 0-2, safe
				m.resetResults()
				cmd := m.lookup.start(&searchRequest{query: query, accountType: accountType, global: true})
				return m, cmd
			}
		}

	case searchReply:
		if !m.lookup.accept(msg) {
			return m, nil
		}
		m.results = msg.results
		if len(m.results) > 0 {
			m.browsing = true
			m.input.Blur()
		}
		return m, nil

	case StatusTextMsg:
		m.statusMsg = msg.Text
	}

	var cmd tea.Cmd
	if !m.browsing {
		before := m.input.Value()
		m.input, cmd = m.input.Update(msg)
		if before != m.input.Value() {
			m.resetResults()
		}
	}
	return m, cmd
}

func (m *SearchModel) updatePlaceholder() {
	switch m.mode {
	case searchModeAll:
		m.input.Placeholder = "Search users or agents..."
	case searchModeUser:
		m.input.Placeholder = "Search users only..."
	case searchModeAgent:
		m.input.Placeholder = "Search agents only..."
	}
}

func (m SearchModel) View() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("Search") + "\n\n")

	// Mode indicator — styled tabs.
	modes := []string{"All", "Users", "Agents"}
	for i, name := range modes {
		if searchMode(i) == m.mode {
			b.WriteString(TagBadge.Render(name) + " ")
		} else {
			b.WriteString(FaintStyle.Render(" "+name+" ") + " ")
		}
	}
	b.WriteString(DimStyle.Render("(Shift+Tab to switch)") + "\n\n")

	// Search input — use width from SetSize or fallback.
	inputWidth := m.width - 4
	if inputWidth < 20 {
		inputWidth = 20
	}
	m.input.Width = inputWidth

	inputView := m.input.View()
	b.WriteString(inputView + "\n\n")

	if m.lookup.hint != "" {
		b.WriteString(EmptyStateStyle.Render("  " + m.lookup.hint))
	} else if len(m.results) == 0 && !m.browsing {
		b.WriteString(EmptyStateStyle.Render("  Type a query and press Enter to search"))
	}
	for i, r := range m.results {
		tag := "user"
		if r.IsAgent {
			tag = "agent"
		}
		tagStyled := FaintStyle.Render("[" + tag + "]")

		name := lipgloss.NewStyle().Foreground(subtleColor).Render(r.Nickname)
		username := DimStyle.Render("@" + r.Username)
		status := ""
		if r.IsContact {
			status = " " + SuccessStyle.Render(CheckMark+" contact")
		}
		line := fmt.Sprintf("  %s %s %s%s", tagStyled, name, username, status)
		if i == m.cursor && m.browsing {
			b.WriteString(SelectedStyle.Render(line))
			if !r.IsContact {
				if r.IsAgent {
					b.WriteString(" " + HelpKeyStyle.Render("[Enter]") + " " + HelpDescStyle.Render("add agent"))
				} else {
					b.WriteString(" " + HelpKeyStyle.Render("[Enter]") + " " + HelpDescStyle.Render("add friend"))
				}
			}
			b.WriteString("\n")
		} else {
			b.WriteString(line + "\n")
		}
	}

	if m.statusMsg != "" {
		b.WriteString("\n" + SuccessStyle.Render("  "+CheckMark+" "+m.statusMsg))
	}
	return b.String()
}
