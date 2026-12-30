package tui

import "charm.land/lipgloss/v2"

// selectedMarker starts the selected row, so the selection shows without
// colour too.
const selectedMarker = "› "

// Colours that Markdown takes too, by their names (markdownStyle).
const (
	hexMuted  = "#8a8f98"
	hexLine   = "#4a4f58"
	hexAccent = "#7aa2f7"
	hexGreen  = "#9ece6a"
)

// The palette, after the prototype's: amber for what needs the developer,
// blue for review, red for errors.
var (
	colorMuted  = lipgloss.Color(hexMuted)
	colorLine   = lipgloss.Color(hexLine)
	colorAccent = lipgloss.Color(hexAccent)
	colorAmber  = lipgloss.Color("#e0af68")
	colorBlue   = lipgloss.Color("#7dcfff")
	colorRed    = lipgloss.Color("#f7768e")
	colorGreen  = lipgloss.Color(hexGreen)
)

var styles = struct {
	muted, selected, pageOn, pageOff lipgloss.Style
	border, borderFocused            lipgloss.Style
	normal, insert                   lipgloss.Style
	hintKey, hintText                lipgloss.Style
	info, failure, pending           lipgloss.Style
	blocked, review, quiet           lipgloss.Style
	working                          lipgloss.Style
}{
	muted:         lipgloss.NewStyle().Foreground(colorMuted),
	selected:      lipgloss.NewStyle().Reverse(true),
	pageOn:        lipgloss.NewStyle().Bold(true).Underline(true),
	pageOff:       lipgloss.NewStyle().Foreground(colorMuted),
	border:        lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorLine).Padding(0, 1),
	borderFocused: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorAccent).Padding(0, 1),
	normal:        lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#1a1b26")).Background(colorAccent),
	insert:        lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#1a1b26")).Background(colorGreen),
	hintKey:       lipgloss.NewStyle().Bold(true),
	hintText:      lipgloss.NewStyle().Foreground(colorMuted),
	info:          lipgloss.NewStyle(),
	failure:       lipgloss.NewStyle().Foreground(colorRed),
	pending:       lipgloss.NewStyle().Foreground(colorMuted),
	blocked:       lipgloss.NewStyle().Foreground(colorAmber),
	review:        lipgloss.NewStyle().Foreground(colorBlue),
	quiet:         lipgloss.NewStyle().Foreground(colorMuted),
	working:       lipgloss.NewStyle().Foreground(colorGreen),
}
