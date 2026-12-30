package ui

import "github.com/charmbracelet/lipgloss"

// ---------------------------------------------------------------------------
// Semantic color palette
// ---------------------------------------------------------------------------

var (
	// Core brand colors.
	iris           = lipgloss.Color("#7638E6")
	primaryColor   = lipgloss.AdaptiveColor{Light: string(iris), Dark: "#B99BFF"}
	secondaryColor = lipgloss.Color("#6B7280") // Gray — borders, secondary text.
	tertiaryColor  = lipgloss.Color("#B99BFF") // Light purple — gradients, decorations.
	accentColor    = lipgloss.Color("#10B981") // Green — sender names, success.
	warningColor   = lipgloss.Color("#F59E0B") // Amber — warnings.
	errorColor     = lipgloss.Color("#EF4444") // Red — errors, failures.
	infoColor      = lipgloss.Color("#3B82F6") // Blue — informational highlights.

	// Text hierarchy.
	textColor     = lipgloss.Color("#F9FAFB") // Bright foreground for emphasis.
	subtleColor   = lipgloss.Color("#D1D5DB") // Default foreground.
	mutedColor    = lipgloss.Color("#9CA3AF") // Muted / timestamps.
	faintColor    = lipgloss.Color("#6B7280") // Faintest text / separators.
	dimColor      = lipgloss.Color("#4B5563") // Very dim / decorative.
	disabledColor = lipgloss.Color("#374151") //nolint:unused // reserved for future use.

	// Backgrounds.
	bgBase    = lipgloss.Color("#1F2937") // Base dark background.
	bgSurface = lipgloss.Color("#374151") // Elevated surface (status bar, cards).
	bgOverlay = lipgloss.Color("#4B5563") // Overlay / dialog background.
	bgHover   = lipgloss.Color("#2D3748") // Hover / selected highlight.

	// Accent background (subtle tints for message bubbles).
	bgSelfMsg = lipgloss.Color("#2E1065") //nolint:unused // reserved for message bubble styling.
	bgPeerMsg = lipgloss.Color("#1E293B") //nolint:unused // reserved for message bubble styling.
)

// ---------------------------------------------------------------------------
// Border characters & presets
// ---------------------------------------------------------------------------

const (
	// Box-drawing characters for custom UI.
	BorderThin  = "│" // Thin vertical divider.
	BorderThick = "▌" // Thick left accent bar.

	// Scrollbar glyphs.
	ScrollbarThumb = "┃"
	ScrollbarTrack = "│"

	// Status indicators.
	DotFilled = "●"
	DotEmpty  = "○"
	DotHalf   = "◐"

	// Decorative.
	SepHorizontal = "─"
	ArrowRight    = "→"
	Ellipsis      = "…"
	CheckMark     = "✓"
	CrossMark     = "✗"
	BulletPoint   = "•"
)

// ---------------------------------------------------------------------------
// Spacing tokens
// ---------------------------------------------------------------------------

const (
	PaddingXS = 0
	PaddingS  = 1
	PaddingM  = 2
	PaddingL  = 3
)

// ---------------------------------------------------------------------------
// Component styles
// ---------------------------------------------------------------------------

var (
	// --- Text styles ---

	TitleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(primaryColor).
			Padding(0, PaddingS)

	SubtitleStyle = lipgloss.NewStyle().
			Foreground(subtleColor).
			Padding(0, PaddingS)

	ErrorStyle = lipgloss.NewStyle().
			Foreground(errorColor).
			Bold(true)

	WarningStyle = lipgloss.NewStyle().
			Foreground(warningColor).
			Bold(true)

	InfoStyle = lipgloss.NewStyle().
			Foreground(infoColor)

	SuccessStyle = lipgloss.NewStyle().
			Foreground(accentColor).
			Bold(true)

	MutedStyle = lipgloss.NewStyle().
			Foreground(mutedColor)

	FaintStyle = lipgloss.NewStyle().
			Foreground(faintColor)

	DimStyle = lipgloss.NewStyle().
			Foreground(dimColor)

	// --- Sender / timestamps ---

	SenderStyle = lipgloss.NewStyle().
			Foreground(accentColor).
			Bold(true)

	SelfSenderStyle = lipgloss.NewStyle().
			Foreground(tertiaryColor).
			Bold(true)

	TimeStyle = lipgloss.NewStyle().
			Foreground(mutedColor)

	// --- Badges ---

	UnreadBadge = lipgloss.NewStyle().
			Foreground(textColor).
			Background(iris).
			Padding(0, PaddingS).
			Bold(true)

	TagBadge = lipgloss.NewStyle().
			Foreground(textColor).
			Background(infoColor).
			Padding(0, PaddingS)

	// --- Selection & focus ---

	SelectedStyle = lipgloss.NewStyle().
			Background(bgHover).
			Foreground(textColor)

	ActiveBarStyle = lipgloss.NewStyle().
			Foreground(primaryColor).
			Bold(true)

	// --- Borders ---

	BorderStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(secondaryColor)

	BorderFocusedStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(primaryColor)

	BorderDimStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(dimColor)

	// --- Inputs ---

	InputStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(primaryColor).
			Padding(0, PaddingS)

	InputDimStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(faintColor).
			Padding(0, PaddingS)

	// --- Status bar ---

	StatusBarStyle = lipgloss.NewStyle().
			Background(bgSurface).
			Foreground(subtleColor).
			Padding(0, PaddingS)

	// --- Cards / containers ---

	CardStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(dimColor).
			Padding(1, PaddingM)

	CardFocusedStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(primaryColor).
				Padding(1, PaddingM)

	// --- Message bubbles ---

	SelfMsgStyle = lipgloss.NewStyle().
			PaddingLeft(1)

	PeerMsgStyle = lipgloss.NewStyle().
			BorderLeft(true).
			BorderStyle(lipgloss.ThickBorder()).
			BorderForeground(dimColor).
			PaddingLeft(1)

	SystemMsgStyle = lipgloss.NewStyle().
			Foreground(mutedColor).
			Italic(true)

	// --- Date separator ---

	DateSepStyle = lipgloss.NewStyle().
			Foreground(faintColor).
			Bold(true)

	// --- Scrollbar ---

	ScrollbarThumbStyle = lipgloss.NewStyle().
				Foreground(mutedColor)

	ScrollbarTrackStyle = lipgloss.NewStyle().
				Foreground(dimColor)

	// --- Dialog / overlay ---

	DialogStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(primaryColor).
			Background(bgBase).
			Padding(1, PaddingM)

	DialogTitleStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(primaryColor).
				Padding(0, PaddingS)

	// --- Help line ---

	HelpKeyStyle = lipgloss.NewStyle().
			Foreground(mutedColor)

	HelpDescStyle = lipgloss.NewStyle().
			Foreground(faintColor)

	HelpSepStyle = lipgloss.NewStyle().
			Foreground(dimColor)

	// --- Empty states ---

	EmptyStateStyle = lipgloss.NewStyle().
			Foreground(faintColor).
			Italic(true)

	// --- Conversation sidebar ---

	SidebarAccentBar = lipgloss.NewStyle().
				Foreground(primaryColor).
				Bold(true)

	ConvNameStyle = lipgloss.NewStyle().
			Foreground(subtleColor)

	ConvNameBoldStyle = lipgloss.NewStyle().
				Foreground(textColor).
				Bold(true)

	MuteIndicatorStyle = lipgloss.NewStyle().
				Foreground(faintColor)

	// --- Avatar placeholder ---

	AvatarStyle = lipgloss.NewStyle().
			Foreground(textColor).
			Background(iris).
			Bold(true).
			Padding(0, PaddingXS).
			Align(lipgloss.Center).
			Width(2)
)
