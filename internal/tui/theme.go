package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// theme is a named color palette (hex strings). Switching a theme reassigns the
// package-level style vars below via applyTheme; there is only ever one TUI
// instance, so the shared mutable palette is safe and keeps every render call
// site unchanged.
type theme struct {
	name      string
	accent    string // primary highlight: titles, focus, selection fill
	secondary string // section headings ("teal" slot)
	good      string // healthy / running / flowing
	bad       string // errors / faults
	warn      string // degraded (e.g. stream reconnecting)
	dim       string // muted text, inactive borders
	text      string // primary foreground
	selInk    string // text drawn on the bright selection fill
	selBg     string // muted fill for the inactive panel's selection
}

// themes are the selectable palettes. The first is the default on launch.
var themes = []theme{
	{
		name: "Honeycomb", accent: "#F5A623", secondary: "#3CCFCF",
		good: "#3FB950", bad: "#F85149", warn: "#F5A623", dim: "#8B8B8B",
		text: "#E6E6E6", selInk: "#0B0B0F", selBg: "#2A2A33",
	},
	{
		name: "Nord", accent: "#88C0D0", secondary: "#81A1C1",
		good: "#A3BE8C", bad: "#BF616A", warn: "#EBCB8B", dim: "#4C566A",
		text: "#D8DEE9", selInk: "#2E3440", selBg: "#434C5E",
	},
	{
		name: "Dracula", accent: "#BD93F9", secondary: "#8BE9FD",
		good: "#50FA7B", bad: "#FF5555", warn: "#F1FA8C", dim: "#6272A4",
		text: "#F8F8F2", selInk: "#282A36", selBg: "#44475A",
	},
	{
		name: "Gruvbox", accent: "#FE8019", secondary: "#83A598",
		good: "#B8BB26", bad: "#FB4934", warn: "#FABD2F", dim: "#928374",
		text: "#EBDBB2", selInk: "#1D2021", selBg: "#3C3836",
	},
	{
		name: "Solarized", accent: "#B58900", secondary: "#2AA198",
		good: "#859900", bad: "#DC322F", warn: "#CB4B16", dim: "#586E75",
		text: "#93A1A1", selInk: "#002B36", selBg: "#073642",
	},
}

// ---- live palette (set by applyTheme) ----
var (
	accent    color.Color
	teal      color.Color
	good      color.Color
	bad       color.Color
	dim       color.Color
	textColor color.Color
	selInk    color.Color
	selBg     color.Color
)

// ---- live styles (rebuilt by applyTheme) ----
var (
	titleStyle lipgloss.Style
	dimStyle   lipgloss.Style
	textStyle  lipgloss.Style
	goodStyle  lipgloss.Style
	badStyle   lipgloss.Style
	warnStyle  lipgloss.Style
	tealStyle  lipgloss.Style

	panelStyle       lipgloss.Style
	panelActiveStyle lipgloss.Style

	selFocusedStyle lipgloss.Style
	selBlurredStyle lipgloss.Style
	selBarFocused   lipgloss.Style
	selBarBlurred   lipgloss.Style

	headStyle  lipgloss.Style
	modalStyle lipgloss.Style
)

func init() { applyTheme(themes[0]) }

// applyTheme swaps the live palette and rebuilds every derived style.
func applyTheme(t theme) {
	accent, teal, good, bad = lipgloss.Color(t.accent), lipgloss.Color(t.secondary), lipgloss.Color(t.good), lipgloss.Color(t.bad)
	dim, textColor, selInk, selBg = lipgloss.Color(t.dim), lipgloss.Color(t.text), lipgloss.Color(t.selInk), lipgloss.Color(t.selBg)

	titleStyle = lipgloss.NewStyle().Foreground(accent).Bold(true)
	dimStyle = lipgloss.NewStyle().Foreground(dim)
	textStyle = lipgloss.NewStyle().Foreground(textColor)
	goodStyle = lipgloss.NewStyle().Foreground(good)
	badStyle = lipgloss.NewStyle().Foreground(bad)
	warnStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(t.warn))
	tealStyle = lipgloss.NewStyle().Foreground(teal)

	panelStyle = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder(), true).
		BorderForeground(dim).
		Padding(0, 1)
	panelActiveStyle = panelStyle.BorderForeground(accent)

	// Selection: the focused panel highlights with a solid accent fill + bar;
	// the inactive panel uses a muted fill so it stays legible without competing.
	selFocusedStyle = lipgloss.NewStyle().Background(accent).Foreground(selInk).Bold(true)
	selBlurredStyle = lipgloss.NewStyle().Background(selBg).Foreground(textColor)
	selBarFocused = lipgloss.NewStyle().Foreground(accent)
	selBarBlurred = lipgloss.NewStyle().Foreground(dim)

	headStyle = lipgloss.NewStyle().Foreground(teal).Bold(true)

	modalStyle = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder(), true).
		BorderForeground(accent).
		Background(selBg).
		Padding(1, 2)
}
