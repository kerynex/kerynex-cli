package ui

// ---------------------------------------------------------------------------
// Responsive layout helpers
// ---------------------------------------------------------------------------

// LayoutMode describes the terminal width class.
type LayoutMode int

const (
	LayoutCompact LayoutMode = iota // < 80 columns
	LayoutNormal                    // 80 – 119 columns
	LayoutWide                      // >= 120 columns

	// Breakpoints.
	breakpointCompact = 80
	breakpointWide    = 120

	// Fixed sidebar widths per layout mode.
	sidebarWidthNormal = 28 // chars for 80-119 col terminals
	sidebarWidthWide   = 32 // chars for >= 120 col terminals

	// Minimum usable dimensions.
	minContentHeight = 5
	minChatWidth     = 30

	// Reserved rows in main layout.
	statusBarRows = 2 // separator line + content
	helpLineRows  = 1

	// Chat sub-layout reserved rows.
	chatHeaderRows    = 1
	chatSeparatorRows = 2 // top+bottom separator
	chatInputMinRows  = 1
	chatInputMaxRows  = 5
)

// GetLayoutMode returns the layout mode for the given terminal width.
func GetLayoutMode(width int) LayoutMode {
	switch {
	case width < breakpointCompact:
		return LayoutCompact
	case width >= breakpointWide:
		return LayoutWide
	default:
		return LayoutNormal
	}
}

// IsCompact returns true when the sidebar should collapse.
func IsCompact(width int) bool {
	return width < breakpointCompact
}

// SidebarWidth computes the sidebar width for the given terminal width.
// In compact mode the sidebar gets full width; in normal/wide it uses a fixed width.
func SidebarWidth(totalWidth int) int {
	mode := GetLayoutMode(totalWidth)
	switch mode {
	case LayoutCompact:
		return totalWidth // full-screen page switching
	case LayoutWide:
		return sidebarWidthWide
	default:
		return sidebarWidthNormal
	}
}

// DividerWidth returns the divider column width (0 when compact).
func DividerWidth(totalWidth int) int {
	if IsCompact(totalWidth) {
		return 0
	}
	return 1
}

// ChatWidth computes the chat area width.
// In compact mode, chat takes the full width.
func ChatWidth(totalWidth int) int {
	if IsCompact(totalWidth) {
		return totalWidth
	}
	sw := SidebarWidth(totalWidth)
	dw := DividerWidth(totalWidth)
	cw := totalWidth - sw - dw
	if cw < minChatWidth {
		cw = minChatWidth
	}
	return cw
}

// ContentHeight returns the usable content height for sidebar/chat.
func ContentHeight(totalHeight int) int {
	h := totalHeight - statusBarRows - helpLineRows
	if h < minContentHeight {
		h = minContentHeight
	}
	return h
}

// ChatContentHeight returns the usable height inside the chat area,
// accounting for the header, separators, and input.
func ChatContentHeight(chatHeight, inputRows int) int {
	h := chatHeight - chatHeaderRows - chatSeparatorRows - inputRows
	if h < 1 {
		h = 1
	}
	return h
}

// ClampInputRows clamps the input row count to [chatInputMinRows, chatInputMaxRows].
func ClampInputRows(rows int) int {
	if rows < chatInputMinRows {
		return chatInputMinRows
	}
	if rows > chatInputMaxRows {
		return chatInputMaxRows
	}
	return rows
}

// CenterHorizontal returns left-padding to center content of the given width
// in a container of containerWidth.
func CenterHorizontal(containerWidth, contentWidth int) int {
	pad := (containerWidth - contentWidth) / 2
	if pad < 0 {
		return 0
	}
	return pad
}

// CenterVertical returns top-padding to center content of the given height
// in a container of containerHeight.
func CenterVertical(containerHeight, contentHeight int) int {
	pad := (containerHeight - contentHeight) / 2
	if pad < 0 {
		return 0
	}
	return pad
}

// ClampWidth clamps w to [minW, maxW].
func ClampWidth(w, minW, maxW int) int {
	if w < minW {
		return minW
	}
	if w > maxW {
		return maxW
	}
	return w
}

// FormWidth returns the ideal huh form width for the given terminal width.
func FormWidth(termWidth int) int {
	w := termWidth - 4
	if w > 64 {
		w = 64
	}
	if w < 30 {
		w = 30
	}
	return w
}
