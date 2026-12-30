package ui

import "strings"

// Scrollbar renders a compact vertical scrollbar. Returns an empty string
// when the content fits entirely within the viewport.
func Scrollbar(height, contentSize, viewportSize, offset int) string {
	if height <= 0 || contentSize <= viewportSize {
		return ""
	}

	thumbSize := max(1, height*viewportSize/contentSize)

	maxOffset := contentSize - viewportSize
	if maxOffset <= 0 {
		return ""
	}

	trackSpace := height - thumbSize
	thumbPos := 0
	if trackSpace > 0 && maxOffset > 0 {
		thumbPos = min(trackSpace, offset*trackSpace/maxOffset)
	}

	var sb strings.Builder
	for i := range height {
		if i > 0 {
			sb.WriteString("\n")
		}
		if i >= thumbPos && i < thumbPos+thumbSize {
			sb.WriteString(ScrollbarThumbStyle.Render(ScrollbarThumb))
		} else {
			sb.WriteString(ScrollbarTrackStyle.Render(ScrollbarTrack))
		}
	}
	return sb.String()
}
