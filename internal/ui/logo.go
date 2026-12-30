package ui

import "github.com/charmbracelet/lipgloss"

// A six-row rendition of the courier bird for Unicode terminals.
const logo = `      ⣠⣶⣿⣿⣛⣶⣄⣀⣀
⠠⣤⣤⣤⣤⣬⣭⣝⠻⣿⣿⡟⠉⠉
 ⠙⢷⣄⡈⠉⠛⢿⣷⣿⡟      Kerynex
   ⠉⣻⣿⣶⣶⡿⠋
   ⣴⣿⡿⠛⠁
  ⡼⠛⠁`

// RenderLogo keeps the login form visible in narrow terminals.
func RenderLogo(width int) string {
	if width < 50 {
		return RenderLogoSmall()
	}
	return lipgloss.NewStyle().Foreground(primaryColor).Bold(true).Render(logo) + "\n"
}

// RenderLogoSmall renders the wordmark without graphics.
func RenderLogoSmall() string {
	return lipgloss.NewStyle().Foreground(primaryColor).Bold(true).Render("Kerynex")
}
