package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSearchFeedbackAndLateReplies(t *testing.T) {
	m := NewSearchModel()
	m.input.SetValue("bird")
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	m, first := m.Update(enter)
	m, second := m.Update(enter)
	old := first().(*searchRequest)
	current := second().(*searchRequest)
	if old == current || !current.global || current.query != "bird" {
		t.Fatal("wrong request identity")
	}
	m, _ = m.Update(searchReply{request: old, results: []searchResult{{Username: "old"}}})
	if m.browsing || !strings.Contains(m.View(), "Searching") {
		t.Fatal("stale reply replaced an active request")
	}
	m, _ = m.Update(searchReply{request: current})
	if !strings.Contains(m.View(), "No matches") || !m.input.Focused() {
		t.Fatal("missing empty state")
	}
	m, retry := m.Update(enter)
	m, _ = m.Update(searchReply{request: retry().(*searchRequest), failed: true})
	if !strings.Contains(m.View(), "Search failed") || strings.Contains(m.View(), "No matches") {
		t.Fatal("request failure hidden")
	}
	m, request := m.Update(enter)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	m, _ = m.Update(searchReply{request: request().(*searchRequest), results: []searchResult{{Username: "stale"}}})
	if len(m.results) != 0 || m.mode != searchModeUser || !m.input.Focused() {
		t.Fatal("filter change must invalidate results")
	}
	m, next := m.Update(enter)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	m, _ = m.Update(searchReply{request: next().(*searchRequest), results: []searchResult{{Username: "stale"}}})
	if len(m.results) != 0 {
		t.Fatal("editing must invalidate results")
	}
}

func TestContactSearchRecoveryAndAgentSelection(t *testing.T) {
	m := NewContactListModel(nil)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	m.searchInput.SetValue("bird")
	for _, failed := range []bool{false, true} {
		var cmd tea.Cmd
		m, cmd = m.Update(enter)
		req := cmd().(*searchRequest)
		if req.global {
			t.Fatal("wrong search page")
		}
		m, _ = m.Update(searchReply{request: req, failed: failed})
		if !m.searchInput.Focused() || strings.Contains(m.View(), "Search failed") != failed || strings.Contains(m.View(), "No matches") == failed {
			t.Fatal("cannot edit query after unsuccessful search")
		}
	}
	m, cmd := m.Update(enter)
	m, _ = m.Update(searchReply{request: cmd().(*searchRequest), results: []searchResult{{UserID: 7, Username: "bird", IsAgent: true}}})
	m, selectAgent := m.Update(enter)
	if selected, ok := selectAgent().(AddContactCmd); !ok || selected.UserID != 7 {
		t.Fatal("agents use direct add")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if !m.searchInput.Focused() || len(m.searchList.Items()) != 0 {
		t.Fatal("tab must allow another search")
	}
}
