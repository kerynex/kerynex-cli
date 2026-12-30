package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/kerynex/kerynex-cli/internal/config"
	"strings"
	"testing"
)

func TestLoginOptions(t *testing.T) {
	for _, passwordOnly := range []bool{true, false} {
		m := newLoginModel(config.LoginOptions{PasswordOnly: passwordOnly})
		m.width = 90
		*m.identityBuf = "person@example.org"
		m, _ = m.handleFormComplete()
		if passwordOnly && (m.step != loginStepPassword || m.IsLoading()) {
			t.Fatal("expected password form without sending a request")
		}
		if !passwordOnly && m.step != loginStepMethod {
			t.Fatal("expected method selection")
		}
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if m.step != loginStepIdentity || m.options.PasswordOnly != passwordOnly {
			t.Fatal("back lost service mode")
		}
	}
}

func TestProfileEditing(t *testing.T) {
	for _, key := range []string{"n", "s", "u"} {
		m := NewProfileModel()
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if !m.Editing() {
			t.Fatal("expected editable profile")
		}
	}
}

func TestRecoveryFlow(t *testing.T) {
	m := newLoginModel(config.LoginOptions{EmailOnly: true})
	m.width = 90
	*m.identityBuf = "person@example.org"
	m, _ = m.handleFormComplete()
	*m.methodBuf = "reset"
	m, _ = m.handleFormComplete()
	if !m.IsLoading() || !m.resetting() {
		t.Fatal("expected a reset request")
	}
	m, _ = m.Update(VerifyCodeSentMsg{VerifyToken: "verification"})
	*m.codeBuf = "digits"
	m, _ = m.handleFormComplete()
	if !m.IsLoading() || !m.resetting() || m.VerifyToken() != "verification" {
		t.Fatal("wrong code submission route")
	}
	m, _ = m.Update(resetVerifiedMsg{token: "confirmation"})
	if m.step != loginStepNewPassword || m.codeBuf != nil || m.VerifyToken() != "confirmation" {
		t.Fatal("expected confirmation credentials only")
	}
	*m.passwordBuf = "SampleValue1"
	m, _ = m.handleFormComplete()
	m, _ = m.Update(passwordUpdatedMsg{})
	if !m.UsePassword() || m.step != loginStepPassword || m.VerifyToken() != "" || m.Password() != "" || m.Identity() != "person@example.org" {
		t.Fatal("expected a clean login form with the same identity")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.methodBuf != nil || m.passwordBuf != nil || m.step != loginStepIdentity {
		t.Fatal("back retained credentials")
	}
}

func TestResetPolicy(t *testing.T) {
	for _, s := range []string{"Short1", "uppercase1", "LOWERCASE1", "NoDigits", "Aa1" + strings.Repeat("界", 24)} {
		if validateNewPassword(s) == nil {
			t.Fatal("accepted invalid new password")
		}
	}
	if err := validateNewPassword("Aa1" + strings.Repeat("界", 23)); err != nil {
		t.Fatal(err)
	}
}
