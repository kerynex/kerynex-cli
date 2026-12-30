package ui

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/kerynex/kerynex-cli/internal/config"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
)

type loginStep int

const (
	loginStepIdentity loginStep = iota
	loginStepMethod
	loginStepCode
	loginStepPassword
	loginStepNewPassword
)

type LoginModel struct {
	options config.LoginOptions
	step    loginStep
	form    *huh.Form

	// Heap-allocated form bindings — shared between huh and this model,
	// so they survive Bubble Tea value-copy semantics.
	identityBuf *string
	methodBuf   *string
	codeBuf     *string
	passwordBuf *string

	identityType apiv1.IdentityType
	verifyToken  string
	err          string
	loading      bool
	actionFired  bool // prevents duplicate handleLoginAction calls
	spinner      spinner.Model
	width        int
	height       int
}

// Login result messages.
type LoginSuccessMsg struct {
	UserID      int32
	IdentityKey string
}
type LoginErrorMsg struct{ Err error }
type resetVerifiedMsg struct{ token string }
type passwordUpdatedMsg struct{}
type VerifyCodeSentMsg struct{ VerifyToken string }

func newIdentityForm(identity *string, options config.LoginOptions) *huh.Form {
	title, desc, placeholder := "Phone or Email", "Enter your phone number (with country code) or email.", "e.g. +12025550101 or you@example.com"
	if options.EmailOnly {
		title, desc, placeholder = "Email", "Enter your email.", "you@example.com"
	} else if options.PhoneOnly {
		title, desc, placeholder = "Phone", "Enter your phone number with country code.", "+12025550101"
	}
	return huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title(title).
				Description(desc).
				Placeholder(placeholder).
				Value(identity).
				Validate(func(s string) error {
					s = strings.TrimSpace(s)
					if options.PhoneOnly && strings.Contains(s, "@") {
						return fmt.Errorf("phone number required")
					}
					if options.EmailOnly && !strings.Contains(s, "@") {
						return fmt.Errorf("email required")
					}
					if s == "" {
						return fmt.Errorf("identity is required")
					}
					return nil
				}),
		).Title("Sign In"),
	).WithShowHelp(false).WithShowErrors(true)
}

func newMethodForm(method *string) *huh.Form {
	return huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title("Login Method").
				Description("Choose how you want to sign in.").
				Options(
					huh.NewOption("Password", "password"),
					huh.NewOption("Verification Code", "code"),
					huh.NewOption("Forgot password", "reset"),
				).
				Value(method),
		),
	).WithShowHelp(false)
}

func newCodeForm(code *string) *huh.Form {
	return huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Verification Code").
				Description("Enter the code sent to your phone/email.").
				Placeholder("Verification code").
				CharLimit(10).
				Value(code).
				Validate(func(s string) error {
					if strings.TrimSpace(s) == "" {
						return fmt.Errorf("code is required")
					}
					return nil
				}),
		),
	).WithShowHelp(false).WithShowErrors(true)
}

func newResetForm(password *string) *huh.Form {
	var confirm string
	return huh.NewForm(huh.NewGroup(
		huh.NewInput().Title("New password").Description("At least 8 characters with upper and lower case letters and a digit.").EchoMode(huh.EchoModePassword).Value(password).Validate(validateNewPassword),
		huh.NewInput().Title("Confirm new password").EchoMode(huh.EchoModePassword).Value(&confirm).Validate(func(value string) error {
			if value != *password {
				return fmt.Errorf("passwords do not match")
			}
			return nil
		}),
	)).WithShowHelp(false).WithShowErrors(true)
}
func validateNewPassword(p string) error {
	if utf8.RuneCountInString(p) < 8 || len(p) > 72 || strings.IndexFunc(p, unicode.IsUpper) < 0 || strings.IndexFunc(p, unicode.IsLower) < 0 || strings.IndexFunc(p, unicode.IsDigit) < 0 {
		return fmt.Errorf("use at least 8 characters, up to 72 bytes, with uppercase, lowercase and a digit")
	}
	return nil
}
func (m LoginModel) resetting() bool { return m.methodBuf != nil && *m.methodBuf == "reset" }

func newPasswordForm(password *string) *huh.Form {
	return huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Password").
				Description("Enter your account password.").
				EchoMode(huh.EchoModePassword).
				CharLimit(128).
				Value(password).
				Validate(func(s string) error {
					if s == "" {
						return fmt.Errorf("password is required")
					}
					return nil
				}),
		),
	).WithShowHelp(false).WithShowErrors(true)
}

func NewLoginModel() LoginModel { return newLoginModel(config.LoginOptions{}) }

func newLoginModel(options config.LoginOptions) LoginModel {
	buf := new(string)
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(primaryColor)
	return LoginModel{
		step:        loginStepIdentity,
		options:     options,
		form:        newIdentityForm(buf, options),
		identityBuf: buf,
		spinner:     s,
	}
}

func (m LoginModel) Init() tea.Cmd {
	return tea.Batch(m.form.Init(), m.spinner.Tick)
}

func (m LoginModel) Update(msg tea.Msg) (LoginModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.form = m.form.WithWidth(FormWidth(msg.Width))

	case tea.KeyMsg:
		if msg.String() == "esc" && m.step > loginStepIdentity && !m.loading {
			m.step = loginStepIdentity
			m.verifyToken = ""
			m.codeBuf, m.passwordBuf, m.methodBuf = nil, nil, nil
			m.identityBuf = new(string)
			m.err = ""
			m.form = newIdentityForm(m.identityBuf, m.options)
			m.form = m.form.WithWidth(FormWidth(m.width))
			return m, m.form.Init()
		}

	case resetVerifiedMsg:
		m.step = loginStepNewPassword
		m.verifyToken = msg.token
		m.codeBuf = nil
		m.passwordBuf = new(string)
		m.err = ""
		m.loading = false
		m.form = newResetForm(m.passwordBuf).WithWidth(FormWidth(m.width))
		return m, m.form.Init()
	case passwordUpdatedMsg:
		m.verifyToken = ""
		m.loading = false
		m.err = ""
		m.step = loginStepPassword
		*m.methodBuf = "password"
		m.passwordBuf = new(string)
		m.form = newPasswordForm(m.passwordBuf).WithWidth(FormWidth(m.width))
		return m, m.form.Init()
	case VerifyCodeSentMsg:
		m.verifyToken = msg.VerifyToken
		m.step = loginStepCode
		m.codeBuf = new(string)
		m.loading = false
		m.err = ""
		m.form = newCodeForm(m.codeBuf)
		m.form = m.form.WithWidth(FormWidth(m.width))
		return m, m.form.Init()

	case LoginErrorMsg:
		m.SetError(loginErrorText(msg.Err))
		return m, m.form.Init()
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}

	// A completed form can still receive cursor, focus and resize messages.
	// Never submit it again while waiting for the server.
	if m.loading {
		return m, nil
	}

	// Delegate to huh form.
	model, cmd := m.form.Update(msg)
	if f, ok := model.(*huh.Form); ok {
		m.form = f
	}

	// Check form completion.
	if m.form.State == huh.StateCompleted {
		return m.handleFormComplete()
	}

	return m, cmd
}

func (m LoginModel) handleFormComplete() (LoginModel, tea.Cmd) {
	switch m.step {
	case loginStepIdentity:
		*m.identityBuf = strings.TrimSpace(*m.identityBuf)
		if strings.Contains(*m.identityBuf, "@") {
			m.identityType = apiv1.IdentityType_IDENTITY_TYPE_EMAIL
		} else {
			m.identityType = apiv1.IdentityType_IDENTITY_TYPE_PHONE
		}
		m.step = loginStepMethod
		m.methodBuf = new(string)
		*m.methodBuf = "password"
		if m.options.PasswordOnly {
			return m.handleFormComplete()
		}
		m.form = newMethodForm(m.methodBuf)
		m.form = m.form.WithWidth(FormWidth(m.width))
		return m, m.form.Init()

	case loginStepMethod:
		m.loading = true
		m.actionFired = false
		if *m.methodBuf == "password" {
			m.step = loginStepPassword
			m.passwordBuf = new(string)
			m.loading = false
			m.form = newPasswordForm(m.passwordBuf)
			m.form = m.form.WithWidth(FormWidth(m.width))
			return m, m.form.Init()
		}
		// Request verification code — App layer handles this.
		return m, nil

	case loginStepCode:
		if m.codeBuf != nil {
			*m.codeBuf = strings.TrimSpace(*m.codeBuf)
		}
		m.loading = true
		m.actionFired = false
		return m, nil // App layer handles VerifyCodeCmd.

	case loginStepPassword, loginStepNewPassword:
		m.loading = true
		m.actionFired = false
		return m, nil
	}
	return m, nil
}

func (m LoginModel) View() string {
	var b strings.Builder
	formWidth := FormWidth(m.width)

	// Logo.
	b.WriteString(RenderLogo(m.width))
	b.WriteString("\n")

	// Step indicator — themed progress bar.
	steps := []string{"Identity", "Method", "Credentials"}
	currentIdx := 0
	switch m.step {
	case loginStepIdentity:
		currentIdx = 0
	case loginStepMethod:
		currentIdx = 1
	case loginStepCode, loginStepPassword, loginStepNewPassword:
		currentIdx = 2
	}

	var stepParts []string
	if m.options.PasswordOnly {
		steps = []string{"Identity", "Password"}
		if currentIdx > 0 {
			currentIdx = 1
		}
	}
	for i, name := range steps {
		if i < currentIdx {
			stepParts = append(stepParts, SuccessStyle.Render(CheckMark+" "+name))
		} else if i == currentIdx {
			stepParts = append(stepParts, lipgloss.NewStyle().Bold(true).Foreground(primaryColor).Render(DotFilled+" "+name))
		} else {
			stepParts = append(stepParts, FaintStyle.Render(DotEmpty+" "+name))
		}
	}
	stepLine := strings.Join(stepParts, "  "+DimStyle.Render(ArrowRight)+"  ")
	b.WriteString(stepLine + "\n\n")

	// Identity context (shown after step 1).
	if m.step > loginStepIdentity && m.identityBuf != nil && *m.identityBuf != "" {
		idLabel := "Email"
		idIcon := DotFilled
		if m.identityType == apiv1.IdentityType_IDENTITY_TYPE_PHONE {
			idLabel = "Phone"
		}
		ctx := FaintStyle.Render(idIcon+" "+idLabel+": ") + MutedStyle.Render(*m.identityBuf)
		b.WriteString(ctx + "\n\n")
	}

	// Form or loading state.
	var formContent string
	if m.loading {
		formContent = fmt.Sprintf("  %s Authenticating...\n", m.spinner.View())
	} else {
		formContent = m.form.View()
	}

	// Error display.
	if m.err != "" {
		errLine := ErrorStyle.Render(CrossMark + " " + m.err)
		formContent += "\n\n" + errLine
	}

	b.WriteString(lipgloss.NewStyle().Width(formWidth).Render(formContent) + "\n")

	// Footer hint — only show "Esc back" when there is a previous step.
	var footer string
	if m.step > loginStepIdentity {
		footer = FaintStyle.Render("[Esc] back " + BulletPoint + " [Ctrl+C] quit")
	} else {
		footer = FaintStyle.Render("[Ctrl+C] quit")
	}
	b.WriteString("\n" + footer)

	// Use lipgloss.Place to center the entire block in the terminal.
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, b.String())
}

// Exported accessors for the app layer.
func (m LoginModel) Identity() string {
	if m.identityBuf != nil {
		return *m.identityBuf
	}
	return ""
}
func (m LoginModel) IdentityType() apiv1.IdentityType { return m.identityType }
func (m LoginModel) VerifyToken() string              { return m.verifyToken }
func (m LoginModel) Code() string {
	if m.codeBuf != nil {
		return strings.TrimSpace(*m.codeBuf)
	}
	return ""
}
func (m LoginModel) Password() string {
	if m.passwordBuf != nil {
		return *m.passwordBuf
	}
	return ""
}
func (m LoginModel) UsePassword() bool {
	if m.methodBuf != nil {
		return *m.methodBuf == "password"
	}
	return false
}
func (m LoginModel) Step() loginStep { return m.step }
func (m LoginModel) IsLoading() bool { return m.loading && !m.actionFired }

// ConsumeLoading marks the pending action as fired so handleLoginAction
// won't fire a duplicate command on the next Update cycle.
// The visual loading state (spinner) remains active.
func (m *LoginModel) ConsumeLoading() { m.actionFired = true }

func (m *LoginModel) SetVerifyToken(t string) { m.verifyToken = t; m.loading = false }
func (m *LoginModel) SetError(e string) {
	m.err = e
	m.loading = false
	// Reset the form to non-completed state so that spinner ticks
	// don't re-trigger handleFormComplete and cause an infinite verify loop.
	switch m.step {
	case loginStepIdentity:
		// identity step has no form state to reset on error
	case loginStepCode:
		m.codeBuf = new(string)
		m.form = newCodeForm(m.codeBuf)
		m.form = m.form.WithWidth(FormWidth(m.width))
	case loginStepNewPassword:
		m.passwordBuf = new(string)
		m.form = newResetForm(m.passwordBuf).WithWidth(FormWidth(m.width))
	case loginStepPassword:
		m.passwordBuf = new(string)
		m.form = newPasswordForm(m.passwordBuf)
		m.form = m.form.WithWidth(FormWidth(m.width))
	case loginStepMethod:
		m.methodBuf = new(string)
		*m.methodBuf = "password"
		m.form = newMethodForm(m.methodBuf)
		m.form = m.form.WithWidth(FormWidth(m.width))
	}
}
