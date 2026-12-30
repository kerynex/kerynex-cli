package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestLoginLogo(t *testing.T) {
	for _, width := range []int{24, 49, 50, 80} {
		mark := RenderLogo(width)
		if !strings.Contains(mark, "Kerynex") || lipgloss.Width(mark) > width {
			t.Errorf("logo at %d columns: %q", width, mark)
		}
		if strings.Contains(mark, "\n") != (width >= 50) {
			t.Errorf("unexpected layout at %d columns", width)
		}
	}
}
