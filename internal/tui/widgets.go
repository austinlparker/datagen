package tui

import (
	"fmt"
	"io"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/austin/datagen/internal/apitypes"
)

// ---- list items ----

// scenarioItem adapts a ScenarioInfo to the list.Item interface.
type scenarioItem struct{ apitypes.ScenarioInfo }

func (i scenarioItem) FilterValue() string { return i.Name }

// faultItem adapts a Fault to the list.Item interface.
type faultItem struct{ apitypes.Fault }

func (i faultItem) FilterValue() string { return i.Name }

// ---- delegate ----

// rowDelegate renders compact, single-line list rows with a focus-aware
// selection highlight. focused is flipped by the view each frame so the active
// panel's selection reads bright (amber bar + fill) and the inactive panel's
// reads muted. nameWidth aligns the name column across the two panels.
type rowDelegate struct {
	focused   bool
	nameWidth int
}

func (d *rowDelegate) Height() int                         { return 1 }
func (d *rowDelegate) Spacing() int                        { return 0 }
func (d *rowDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (d *rowDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	selected := index == m.Index()

	// content is the plain (unstyled) row text; rich is the colored version
	// shown when the row is not selected.
	var content, rich string
	switch it := item.(type) {
	case scenarioItem:
		content, rich = scenarioRow(it.ScenarioInfo, d.nameWidth)
	case faultItem:
		content, rich = faultRow(it.Fault, d.nameWidth)
	default:
		return
	}

	width := m.Width()
	if width <= 0 {
		width = lipgloss.Width(content) + 2
	}

	if !selected {
		// One-column gutter keeps unselected rows aligned with the bar.
		fmt.Fprint(w, " "+rich)
		return
	}

	bar := selBarBlurred
	fill := selBlurredStyle
	if d.focused {
		bar = selBarFocused
		fill = selFocusedStyle
	}
	body := fill.Width(width - 1).Render(content)
	fmt.Fprint(w, bar.Render("▌")+body)
}

// scenarioRow returns the plain and richly-styled forms of a scenario row.
func scenarioRow(sc apitypes.ScenarioInfo, nameWidth int) (plain, rich string) {
	ind := "○"
	if sc.Running {
		ind = "●"
	}
	name := padRight(sc.Name, nameWidth)
	knobs := fmt.Sprintf("rps=%s samp=%.2f err×%.1f %s",
		fmtFloat(sc.Knobs.RPS), sc.Knobs.SamplingRate, sc.Knobs.ErrorIntensity,
		diurnalTag(sc.Knobs.Diurnal))

	plain = fmt.Sprintf("%s %s %s", ind, name, knobs)

	indStyle := dimStyle
	if sc.Running {
		indStyle = goodStyle
	}
	rich = indStyle.Render(ind) + " " + textStyle.Render(name) + " " + dimStyle.Render(knobs)
	return plain, rich
}

// faultRow returns the plain and richly-styled forms of a fault row.
func faultRow(f apitypes.Fault, nameWidth int) (plain, rich string) {
	state := "○ off"
	if f.Enabled {
		state = "● ON "
	}
	name := padRight(f.Name, nameWidth)
	intensity := fmt.Sprintf("×%.1f", f.Intensity)

	plain = fmt.Sprintf("%s %s %s", state, name, intensity)

	stateStyle := dimStyle
	if f.Enabled {
		stateStyle = badStyle
	}
	rich = stateStyle.Render(state) + " " + textStyle.Render(name) + " " + tealStyle.Render(intensity)
	return plain, rich
}

// ---- key bindings (drive both input handling and the help footer) ----

type keyMap struct {
	Up      key.Binding
	Down    key.Binding
	Tab     key.Binding
	Theme   key.Binding
	Quit    key.Binding
	Start   key.Binding
	Stop    key.Binding
	RPS     key.Binding
	Samp    key.Binding
	Err     key.Binding
	Diurnal key.Binding
	Toggle  key.Binding
	Inten   key.Binding
}

func newKeyMap() keyMap {
	return keyMap{
		Up:      key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
		Down:    key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
		Tab:     key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "panel")),
		Theme:   key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "theme")),
		Quit:    key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),
		Start:   key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "start")),
		Stop:    key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "stop")),
		RPS:     key.NewBinding(key.WithKeys("+", "=", "-", "_"), key.WithHelp("+/-", "rps")),
		Samp:    key.NewBinding(key.WithKeys("[", "]"), key.WithHelp("[ ]", "samp")),
		Err:     key.NewBinding(key.WithKeys("e", "E"), key.WithHelp("e/E", "err")),
		Diurnal: key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "diurnal")),
		Toggle:  key.NewBinding(key.WithKeys(" ", "enter"), key.WithHelp("space", "toggle")),
		Inten:   key.NewBinding(key.WithKeys("<", ",", ">", "."), key.WithHelp("< >", "intensity")),
	}
}
