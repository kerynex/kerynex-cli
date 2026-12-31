package ui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ---------------------------------------------------------------------------
// Dialog overlay
// ---------------------------------------------------------------------------

// DialogKind identifies the type of dialog.
type DialogKind int

const (
	DialogConfirm DialogKind = iota
	DialogHelp
	DialogInfo
)

// DialogModel renders a centered overlay on top of the main UI.
type DialogModel struct {
	visible bool
	kind    DialogKind
	title   string
	body    string
	onYes   tea.Cmd
	width   int
	height  int
}

// DialogShowMsg opens a dialog.
type DialogShowMsg struct {
	Kind  DialogKind
	Title string
	Body  string
	OnYes tea.Cmd
}

// DialogCloseMsg closes the current dialog.
type DialogCloseMsg struct{}

func NewDialogModel() DialogModel { return DialogModel{} }

func (m DialogModel) Visible() bool { return m.visible }

func (m DialogModel) Update(msg tea.Msg) (DialogModel, tea.Cmd) {
	if !m.visible {
		switch msg := msg.(type) {
		case DialogShowMsg:
			m.visible = true
			m.kind = msg.Kind
			m.title = msg.Title
			m.body = msg.Body
			m.onYes = msg.OnYes
		}
		return m, nil
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case DialogCloseMsg:
		m.visible = false
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "esc", "n", "N":
			m.visible = false
			return m, nil
		case "y", "Y", "enter":
			m.visible = false
			if m.onYes != nil {
				return m, m.onYes
			}
			return m, nil
		}
	}
	return m, nil
}

// View renders the dialog box. Caller is responsible for overlaying it.
func (m DialogModel) View(containerWidth, containerHeight int) string {
	if !m.visible {
		return ""
	}

	maxW := containerWidth - 8
	if maxW > 60 {
		maxW = 60
	}
	if maxW < 20 {
		maxW = 20
	}

	var sb strings.Builder

	// Title.
	if m.title != "" {
		sb.WriteString(DialogTitleStyle.Render(m.title))
		sb.WriteString("\n\n")
	}

	// Body.
	sb.WriteString(lipgloss.NewStyle().Width(maxW - 4).Render(m.body))

	// Footer.
	switch m.kind {
	case DialogConfirm:
		sb.WriteString("\n\n")
		yBtn := lipgloss.NewStyle().
			Foreground(textColor).
			Background(iris).
			Padding(0, PaddingS).
			Bold(true).
			Render("[Y] Confirm")
		nBtn := lipgloss.NewStyle().
			Foreground(subtleColor).
			Background(bgOverlay).
			Padding(0, PaddingS).
			Render("[N] Cancel")
		sb.WriteString(yBtn + "  " + nBtn)
	case DialogHelp, DialogInfo:
		sb.WriteString("\n\n")
		sb.WriteString(FaintStyle.Render("[Esc] close"))
	}

	content := sb.String()
	box := DialogStyle.Width(maxW).Render(content)
	return box
}

// ---------------------------------------------------------------------------
// Toast notification
// ---------------------------------------------------------------------------

// ToastModel shows transient notifications that auto-dismiss.
type ToastModel struct {
	message  string
	style    lipgloss.Style
	visible  bool
	duration time.Duration
}

type toastTickMsg struct{}
type ToastShowMsg struct {
	Message  string
	IsError  bool
	Duration time.Duration
}

func NewToastModel() ToastModel {
	return ToastModel{duration: 3 * time.Second}
}

func (m ToastModel) Visible() bool { return m.visible }

func (m ToastModel) Update(msg tea.Msg) (ToastModel, tea.Cmd) {
	switch msg := msg.(type) {
	case ToastShowMsg:
		m.message = msg.Message
		m.visible = true
		d := msg.Duration
		if d == 0 {
			d = 3 * time.Second
		}
		m.duration = d
		if msg.IsError {
			m.style = lipgloss.NewStyle().
				Foreground(textColor).
				Background(errorColor).
				Padding(0, PaddingS).
				Bold(true)
		} else {
			m.style = lipgloss.NewStyle().
				Foreground(textColor).
				Background(accentColor).
				Padding(0, PaddingS)
		}
		return m, tea.Tick(m.duration, func(time.Time) tea.Msg { return toastTickMsg{} })
	case toastTickMsg:
		m.visible = false
	}
	return m, nil
}

func (m ToastModel) View() string {
	if !m.visible || m.message == "" {
		return ""
	}
	return m.style.Render(m.message)
}

// ---------------------------------------------------------------------------
// Help panel content builder
// ---------------------------------------------------------------------------

// HelpSection groups related key bindings for the help dialog.
type HelpSection struct {
	Title    string
	Bindings []HelpBinding
}

// HelpBinding is a single key → description pair.
type HelpBinding struct {
	Key  string
	Desc string
}

// RenderHelpPanel builds a formatted help dialog body from sections.
func RenderHelpPanel(sections []HelpSection, width int) string {
	var sb strings.Builder
	for i, sec := range sections {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(lipgloss.NewStyle().Bold(true).Foreground(primaryColor).Render(sec.Title))
		sb.WriteString("\n")
		for _, b := range sec.Bindings {
			key := HelpKeyStyle.Width(12).Render(b.Key)
			desc := HelpDescStyle.Render(b.Desc)
			sb.WriteString("  " + key + " " + desc + "\n")
		}
	}
	return sb.String()
}

// BuildHelpSections returns the full help content for the application.
func BuildHelpSections() []HelpSection {
	return []HelpSection{
		{
			Title: "Global",
			Bindings: []HelpBinding{
				{"Ctrl+C", "Quit application"},
				{"Ctrl+G", "Privacy, reports and support"},
				{"Ctrl+Q", "Quit application"},
				{"?", "Toggle help panel"},
				{"Esc", "Go back / close dialog"},
			},
		},
		{
			Title: "Sidebar (Conversations)",
			Bindings: []HelpBinding{
				{"j / k", "Navigate up / down"},
				{"Enter", "Open conversation"},
				{"Tab", "Switch to chat input"},
				{"/", "Search conversations"},
				{"c", "Open contacts"},
				{"p", "Open profile"},
			},
		},
		{
			Title: "Chat",
			Bindings: []HelpBinding{
				{"Enter", "Send message"},
				{"Alt+Enter", "New line in input"},
				{"Tab", "Switch to sidebar"},
				{"PgUp/PgDn", "Scroll chat history"},
			},
		},
		{
			Title: "Contacts",
			Bindings: []HelpBinding{
				{"j / k", "Navigate"},
				{"/", "Search users"},
				{"p", "View pending requests"},
				{"a", "Accept request"},
				{"r", "Reject request"},
			},
		},
		{
			Title: "Search",
			Bindings: []HelpBinding{
				{"Enter", "Search / add contact"},
				{"Tab", "Toggle results / input"},
				{"Shift+Tab", "Switch search mode"},
				{"j / k", "Navigate results"},
			},
		},
		{
			Title: "Profile",
			Bindings: []HelpBinding{
				{"n", "Edit nickname"},
				{"s", "Edit signature"},
				{"u", "Set username"},
				{"L", "Logout"},
			},
		},
	}
}
