package ui

import (
	"fmt"
	"image/color"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/lucasb-eyer/go-colorful"
)

// ForegroundGrad renders text with a per-character horizontal color gradient
// blended in HCL color space for perceptually smooth transitions.
func ForegroundGrad(input string, bold bool, c1, c2 color.Color) string {
	runes := []rune(input)
	n := len(runes)
	if n == 0 {
		return ""
	}
	if n == 1 {
		s := lipgloss.NewStyle().Foreground(lipgloss.Color(colorHex(c1)))
		if bold {
			s = s.Bold(true)
		}
		return s.Render(input)
	}

	ramp := blendHCL(n, c1, c2)
	var sb strings.Builder
	for i, r := range runes {
		s := lipgloss.NewStyle().Foreground(lipgloss.Color(colorHex(ramp[i])))
		if bold {
			s = s.Bold(true)
		}
		fmt.Fprint(&sb, s.Render(string(r)))
	}
	return sb.String()
}

// BoldGrad is a convenience wrapper for ForegroundGrad with bold=true.
func BoldGrad(input string, c1, c2 color.Color) string {
	return ForegroundGrad(input, true, c1, c2)
}

// blendHCL returns n colors blended between two stops in HCL color space.
func blendHCL(n int, start, end color.Color) []color.Color {
	a, _ := colorful.MakeColor(start)
	b, _ := colorful.MakeColor(end)

	colors := make([]color.Color, n)
	for i := range n {
		t := float64(i) / float64(n-1)
		colors[i] = a.BlendHcl(b, t).Clamped()
	}
	return colors
}

// colorHex converts a color.Color to a hex string like "#RRGGBB".
func colorHex(c color.Color) string {
	cf, _ := colorful.MakeColor(c)
	return cf.Hex()
}
