package cmd

import "golang.org/x/sys/windows"

func init() {
	// Force UTF-8 code page so emoji and CJK characters render correctly
	// in alt-screen mode (Bubble Tea). Windows Terminal supports UTF-8
	// natively, but the console code page must be explicitly set for
	// Go programs writing to the console handle.
	_ = windows.SetConsoleCP(65001)
	_ = windows.SetConsoleOutputCP(65001)
}
