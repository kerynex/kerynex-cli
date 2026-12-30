package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"testing"
)

func TestPasswordSubmissionIsNotRepeated(t *testing.T) {
	m := NewLoginModel()
	m.step = loginStepPassword
	m.passwordBuf = new(string)
	m.form = newPasswordForm(m.passwordBuf)
	m.form.State = huh.StateCompleted
	m, _ = m.handleFormComplete()
	if !m.IsLoading() {
		t.Fatal("expected a pending login")
	}
	m.ConsumeLoading()
	for _, msg := range []tea.Msg{tea.WindowSizeMsg{Width: 110, Height: 32}, tea.KeyMsg{Type: tea.KeyEnter}} {
		m, _ = m.Update(msg)
		if m.IsLoading() {
			t.Fatal("duplicate login command")
		}
	}
}
