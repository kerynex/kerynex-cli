package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/kerynex/kerynex-cli/internal/store"
)

type GroupInfoModel struct {
	group         *store.GroupCache
	members       []groupMember
	cursor        int
	db            *store.Store
	width, height int
	err           string
	isAdmin       bool
}

type groupMember struct {
	UserID   int32
	Name     string
	Role     string // "owner", "admin", "member"
	JoinedAt int64
}

// Messages.
type LeaveGroupCmd struct{ GroupID int32 }
type DissolveGroupCmd struct{ GroupID int32 }
type RemoveMemberCmd struct {
	GroupID int32
	UserID  int32
}
type InviteMembersCmd struct {
	GroupID int32
	UserIDs []int32
}
type GroupInfoLoadedMsg struct {
	Group   *store.GroupCache
	Members []groupMember
	IsAdmin bool
}

func NewGroupInfoModel(db *store.Store) GroupInfoModel {
	return GroupInfoModel{db: db}
}

func (m *GroupInfoModel) SetGroup(g *store.GroupCache, members []groupMember, isAdmin bool) {
	m.group = g
	m.members = members
	m.isAdmin = isAdmin
	m.cursor = 0
}

func (m GroupInfoModel) Init() tea.Cmd { return nil }

func (m GroupInfoModel) Update(msg tea.Msg) (GroupInfoModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case tea.KeyMsg:
		switch msg.String() {
		case "j", "down":
			if m.cursor < len(m.members)-1 {
				m.cursor++
			}
		case "k", "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "l":
			if m.group != nil {
				gid := m.group.GroupID
				return m, func() tea.Msg { return LeaveGroupCmd{GroupID: gid} }
			}
		case "d":
			if m.isAdmin && m.group != nil {
				gid := m.group.GroupID
				return m, func() tea.Msg { return DissolveGroupCmd{GroupID: gid} }
			}
		case "x":
			if m.isAdmin && m.cursor < len(m.members) {
				mem := m.members[m.cursor]
				if mem.Role == "member" && m.group != nil {
					gid := m.group.GroupID
					uid := mem.UserID
					return m, func() tea.Msg {
						return RemoveMemberCmd{GroupID: gid, UserID: uid}
					}
				}
			}
		}

	case GroupInfoLoadedMsg:
		m.group = msg.Group
		m.members = msg.Members
		m.isAdmin = msg.IsAdmin
		m.cursor = 0
	}
	return m, nil
}

func (m GroupInfoModel) View() string {
	if m.group == nil {
		return EmptyStateStyle.Render("No group selected")
	}

	var b strings.Builder
	b.WriteString(TitleStyle.Render(m.group.Name) + "\n")
	if m.group.Description != "" {
		b.WriteString("  " + MutedStyle.Render(m.group.Description) + "\n")
	}
	b.WriteString("  " + FaintStyle.Render(fmt.Sprintf("Members: %d", len(m.members))) + "\n\n")

	for i, mem := range m.members {
		// Role indicator.
		var roleTag string
		switch mem.Role {
		case "owner":
			roleTag = " " + WarningStyle.Render("owner")
		case "admin":
			roleTag = " " + InfoStyle.Render("admin")
		}

		// Avatar placeholder.
		initial := "?"
		if len([]rune(mem.Name)) > 0 {
			initial = string([]rune(mem.Name)[:1])
		}
		avatar := AvatarStyle.Render(initial)

		name := lipgloss.NewStyle().Foreground(subtleColor).Render(mem.Name)
		line := fmt.Sprintf("  %s %s%s", avatar, name, roleTag)

		if i == m.cursor {
			b.WriteString(SelectedStyle.Render(line))
			if m.isAdmin && mem.Role == "member" {
				b.WriteString(" " + HelpKeyStyle.Render("[x]") + " " + HelpDescStyle.Render("remove"))
			}
			b.WriteString("\n")
		} else {
			b.WriteString(line + "\n")
		}
	}

	b.WriteString("\n")
	var actions []string
	actions = append(actions, HelpKeyStyle.Render("l")+" "+HelpDescStyle.Render("leave"))
	if m.isAdmin {
		actions = append(actions, HelpKeyStyle.Render("d")+" "+HelpDescStyle.Render("dissolve"))
		actions = append(actions, HelpKeyStyle.Render("i")+" "+HelpDescStyle.Render("invite"))
	}
	b.WriteString("  " + strings.Join(actions, "  "))
	b.WriteString("\n" + FaintStyle.Render("[Esc] back"))

	if m.err != "" {
		b.WriteString("\n" + ErrorStyle.Render(CrossMark+" "+m.err))
	}
	return b.String()
}
