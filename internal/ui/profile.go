package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/kerynex/kerynex-cli/internal/store"
)

type profileField int

const (
	profileFieldNone profileField = iota
	profileFieldNickname
	profileFieldSignature
	profileFieldUsername
)

// ProfileModel displays and edits the current user's profile.
type ProfileModel struct {
	profile       *store.MyProfile
	editing       profileField
	editInput     textinput.Model
	width, height int
	statusMsg     string
}

// Messages.
type ProfileLoadedMsg struct{ Profile *store.MyProfile }
type UpdateNicknameCmd struct{ Value string }
type UpdateSignatureCmd struct{ Value string }
type SetUsernameCmd struct{ Value string }
type ProfileUpdatedMsg struct{ Field string }
type ProfileErrorMsg struct{ Err error }
type LogoutCmd struct{}

func NewProfileModel() ProfileModel {
	ti := textinput.New()
	ti.CharLimit = 128
	ti.Width = 40
	return ProfileModel{editInput: ti}
}

func (m ProfileModel) Editing() bool {
	return m.editing != profileFieldNone
}

func (m *ProfileModel) SetProfile(p *store.MyProfile) {
	m.profile = p
}

func (m ProfileModel) Init() tea.Cmd { return nil }

func (m ProfileModel) Update(msg tea.Msg) (ProfileModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case tea.KeyMsg:
		if m.editing != profileFieldNone {
			switch msg.String() {
			case "esc":
				m.editing = profileFieldNone
				return m, nil
			case "enter":
				val := strings.TrimSpace(m.editInput.Value())
				if val == "" {
					m.editing = profileFieldNone
					return m, nil
				}
				field := m.editing
				m.editing = profileFieldNone
				switch field {
				case profileFieldNickname:
					return m, func() tea.Msg { return UpdateNicknameCmd{Value: val} }
				case profileFieldSignature:
					return m, func() tea.Msg { return UpdateSignatureCmd{Value: val} }
				case profileFieldUsername:
					return m, func() tea.Msg { return SetUsernameCmd{Value: val} }
				case profileFieldNone:
					// Already reset above; no action needed.
				}
			}
			var cmd tea.Cmd
			m.editInput, cmd = m.editInput.Update(msg)
			return m, cmd
		}

		switch msg.String() {
		case "L":
			return m, func() tea.Msg { return LogoutCmd{} }
		case "n":
			m.editing = profileFieldNickname
			m.editInput.Placeholder = "New nickname"
			m.editInput.SetValue("")
			m.editInput.Focus()
			return m, textinput.Blink
		case "s":
			m.editing = profileFieldSignature
			m.editInput.Placeholder = "New signature"
			m.editInput.SetValue("")
			m.editInput.Focus()
			return m, textinput.Blink
		case "u":
			m.editing = profileFieldUsername
			m.editInput.Placeholder = "New username"
			m.editInput.SetValue("")
			m.editInput.Focus()
			return m, textinput.Blink
		}

	case ProfileLoadedMsg:
		m.profile = msg.Profile
		m.statusMsg = ""

	case ProfileUpdatedMsg:
		m.statusMsg = fmt.Sprintf("%s updated!", msg.Field)

	case ProfileErrorMsg:
		m.statusMsg = fmt.Sprintf("Error: %v", msg.Err)
	}

	return m, nil
}

func (m ProfileModel) View() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("Profile") + "\n\n")

	if m.profile == nil {
		b.WriteString(EmptyStateStyle.Render("  Loading..."))
		return b.String()
	}

	p := m.profile

	// Profile card.
	// Avatar placeholder — first letter of nickname.
	initial := "?"
	if len([]rune(p.Nickname)) > 0 {
		initial = string([]rune(p.Nickname)[:1])
	}
	avatar := AvatarStyle.Render(initial)

	var cardContent strings.Builder
	cardContent.WriteString(avatar + " " + lipgloss.NewStyle().Bold(true).Foreground(textColor).Render(p.Nickname) + "\n")
	cardContent.WriteString("  " + FaintStyle.Render("@"+p.Username) + "\n\n")
	if p.Signature != "" {
		cardContent.WriteString("  " + MutedStyle.Render(p.Signature) + "\n\n")
	}
	cardContent.WriteString("  " + DimStyle.Render(fmt.Sprintf("ID: %d", p.UserID)))

	b.WriteString(CardStyle.Render(cardContent.String()) + "\n\n")

	if m.editing != profileFieldNone {
		inputWidth := m.width - 6
		if inputWidth < 20 {
			inputWidth = 20
		}
		if inputWidth > 60 {
			inputWidth = 60
		}
		m.editInput.Width = inputWidth
		b.WriteString(InputStyle.Width(inputWidth+2).Render(m.editInput.View()) + "\n")
		b.WriteString("  " + FaintStyle.Render("[Enter] save  [Esc] cancel") + "\n")
	} else {
		b.WriteString("  " + HelpKeyStyle.Render("n") + " " + HelpDescStyle.Render("edit nickname") + "  ")
		b.WriteString(HelpKeyStyle.Render("s") + " " + HelpDescStyle.Render("edit signature") + "  ")
		b.WriteString(HelpKeyStyle.Render("u") + " " + HelpDescStyle.Render("set username") + "\n")
		b.WriteString("  " + HelpKeyStyle.Render("L") + " " + ErrorStyle.Render("logout") + "\n")
	}

	if m.statusMsg != "" {
		if strings.HasPrefix(m.statusMsg, "Error:") {
			b.WriteString("\n  " + ErrorStyle.Render(CrossMark+" "+m.statusMsg) + "\n")
		} else {
			b.WriteString("\n  " + SuccessStyle.Render(CheckMark+" "+m.statusMsg) + "\n")
		}
	}

	b.WriteString("\n" + FaintStyle.Render("[Esc] back"))
	return b.String()
}
