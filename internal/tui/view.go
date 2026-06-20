package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ltable "charm.land/lipgloss/v2/table"

	"github.com/austin/datagen/internal/apitypes"
)

// View renders the whole UI.
func (m *Model) View() tea.View {
	if m.quitting {
		return tea.NewView("")
	}
	if !m.ready {
		v := tea.NewView("starting…")
		v.AltScreen = true
		return v
	}

	header := m.renderHeader()
	panels := lipgloss.JoinHorizontal(lipgloss.Top, m.renderScenarios(), "  ", m.renderFaults())
	stats := m.renderStats()
	footer := m.renderFooter()

	body := lipgloss.JoinVertical(lipgloss.Left, header, panels, stats)

	// Pin the footer to the bottom of the screen so a growing body never pushes
	// it out of view; pad the gap so the layout reads as intentional.
	gap := m.height - lipgloss.Height(body) - lipgloss.Height(footer)
	if gap > 0 {
		body += strings.Repeat("\n", gap)
	}
	out := lipgloss.JoinVertical(lipgloss.Left, body, footer)

	if m.showThemes {
		out = m.overlayThemeModal(out)
	}

	// Hard backstop: never emit more rows/cols than the terminal has.
	out = lipgloss.NewStyle().MaxHeight(m.height).MaxWidth(m.width).Render(out)

	v := tea.NewView(out)
	v.AltScreen = true
	return v
}

// overlayThemeModal composites the theme picker centered over the dashboard.
// The dashboard behind it stays rendered in the live-previewed theme.
func (m *Model) overlayThemeModal(base string) string {
	modal := m.renderThemeModal()
	mx := (m.width - lipgloss.Width(modal)) / 2
	my := (m.height - lipgloss.Height(modal)) / 2
	if mx < 0 {
		mx = 0
	}
	if my < 0 {
		my = 0
	}
	baseLayer := lipgloss.NewLayer(base)
	modalLayer := lipgloss.NewLayer(modal).X(mx).Y(my).Z(1)
	return lipgloss.NewCompositor(baseLayer, modalLayer).Render()
}

// renderThemeModal draws the theme picker: each theme with a color swatch, the
// cursor row highlighted, and key hints.
func (m *Model) renderThemeModal() string {
	rows := []string{titleStyle.Render("Theme"), ""}
	for i, t := range themes {
		name := padRight(t.name, 12)
		row := name + "  " + swatch(t)
		if i == m.themeCursor {
			row = selBarFocused.Render("▌") + selFocusedStyle.Render(" "+name+" ") + "  " + swatch(t)
		} else {
			row = " " + textStyle.Render(name) + "   " + swatch(t)
		}
		rows = append(rows, row)
	}
	rows = append(rows, "", dimStyle.Render("↑/↓ preview · enter apply · esc cancel"))
	return modalStyle.Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
}

// swatch renders a theme's key colors as colored blocks.
func swatch(t theme) string {
	block := func(hex string) string {
		return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render("███")
	}
	return block(t.accent) + block(t.secondary) + block(t.good) + block(t.bad)
}

// layout sizes the list components to the available vertical space so the whole
// UI fits the current terminal. Called on resize and whenever content changes.
func (m *Model) layout() {
	if !m.ready {
		return
	}
	innerW := m.panelInnerWidth()
	m.help.SetWidth(m.innerWidth())

	headerH := lipgloss.Height(m.renderHeader())
	footerH := m.footerHeight()
	statsH := m.statsBoxHeight()

	// Natural panel height is the taller of the two lists; shrink it only if the
	// terminal can't fit everything (the list then pages internally).
	listH := len(m.scenList.Items())
	if n := len(m.faultList.Items()); n > listH {
		listH = n
	}
	if avail := m.height - headerH - footerH - statsH - 3; listH > avail {
		listH = avail
	}
	if listH < 1 {
		listH = 1
	}

	m.scenList.SetSize(innerW, listH)
	m.faultList.SetSize(innerW, listH)
}

func (m *Model) renderHeader() string {
	box, inner := m.boxWidth(), m.innerWidth()

	if m.statusErr != nil {
		msg := badStyle.Render(fmt.Sprintf("cannot reach daemon at %s", m.addr))
		hint := dimStyle.Render(fmt.Sprintf("  (%v) — press q to quit", m.statusErr))
		return panelStyle.Width(box).Render(noWrap(titleStyle.Render("datagen")+"  "+msg+hint, inner))
	}

	s := m.status
	left := titleStyle.Render("datagen") + dimStyle.Render(" v"+orDash(s.Version))
	fields := []string{
		labelVal("up", fmtDuration(s.UptimeSeconds)),
		labelVal("otlp", fmt.Sprintf("%s/%s", orDash(s.Endpoint), orDash(s.Protocol))),
		labelVal("keys", orDash(s.KeyMode)),
		labelVal("metrics", orDash(s.MetricDataset)),
		labelVal("active", fmt.Sprintf("%d", s.ActiveCount)),
	}
	leftPart := left + "   " + strings.Join(fields, dimStyle.Render(" · "))

	// Pin the status icons to the right edge: clip the fields to leave room, then
	// pad them flush so the icons land at the inner border.
	icons := m.linkIcon() + " " + m.flowIcon()
	iconsW := lipgloss.Width(icons)
	leftBox := lipgloss.NewStyle().Width(inner - iconsW).Render(noWrap(leftPart, inner-iconsW))

	return panelStyle.Width(box).Render(leftBox + icons)
}

// linkIcon reports the health of the stats stream connection to the daemon:
// green ● live, amber ● reconnecting, dim ● not yet connected.
func (m *Model) linkIcon() string {
	switch {
	case m.streamErr != nil:
		return warnStyle.Render("●")
	case m.haveStats:
		return goodStyle.Render("●")
	default:
		return dimStyle.Render("●")
	}
}

// flowIcon reports whether telemetry is actively being emitted — i.e. whether
// any scenario is running: green ▶ flowing, dim ⏸ idle.
func (m *Model) flowIcon() string {
	if m.status.ActiveCount > 0 {
		return goodStyle.Render("▶")
	}
	return dimStyle.Render("⏸")
}

func (m *Model) renderScenarios() string {
	style := panelStyle
	if m.focus == focusScenarios {
		style = panelActiveStyle
	}
	w := m.panelWidth()
	title := headStyle.Render("Scenarios")
	body := m.scenList.View()
	if len(m.scenList.Items()) == 0 {
		body = dimStyle.Render("(none)")
	}
	return style.Width(w).Render(lipgloss.JoinVertical(lipgloss.Left, title, body))
}

func (m *Model) renderFaults() string {
	style := panelStyle
	if m.focus == focusFaults {
		style = panelActiveStyle
	}
	w := m.panelWidth()
	title := headStyle.Render("Faults")
	body := m.faultList.View()
	if len(m.faultList.Items()) == 0 {
		body = dimStyle.Render("(none)")
	}
	return style.Width(w).Render(lipgloss.JoinVertical(lipgloss.Left, title, body))
}

// statsHeaders are the RED table columns, in order.
var statsHeaders = []string{
	"scenario", "rps", "traces", "spans", "logs", "metrics", "err%", "p50ms", "p99ms", "dropped",
}

func (m *Model) renderStats() string {
	box, inner := m.boxWidth(), m.innerWidth()
	title := headStyle.Render("Live stats (RED)")

	if !m.haveStats {
		body := dimStyle.Render("waiting for stream…")
		return panelStyle.Width(box).Render(lipgloss.JoinVertical(lipgloss.Left, title, body))
	}

	rows := make([][]string, 0, len(m.stats.Scenarios)+1)
	for _, sc := range m.stats.Scenarios {
		rows = append(rows, statsCells(sc))
	}
	totalRow := len(rows)
	rows = append(rows, statsCells(withName(m.stats.Totals, "TOTAL")))

	cell := lipgloss.NewStyle().Padding(0, 1)
	t := ltable.New().
		Border(lipgloss.NormalBorder()).
		BorderTop(false).BorderBottom(false).BorderLeft(false).BorderRight(false).
		BorderColumn(false).BorderRow(false).BorderHeader(false).
		Width(inner).
		Headers(statsHeaders...).
		Rows(rows...).
		StyleFunc(func(row, col int) lipgloss.Style {
			s := cell
			if col > 0 { // numeric columns right-align
				s = s.Align(lipgloss.Right)
			}
			switch {
			case row == ltable.HeaderRow:
				return s.Foreground(dim)
			case row == totalRow:
				return s.Foreground(accent).Bold(true)
			default:
				return s.Foreground(textColor)
			}
		})

	return panelStyle.Width(box).Render(lipgloss.JoinVertical(lipgloss.Left, title, t.String()))
}

func statsCells(s apitypes.ScenarioStats) []string {
	return []string{
		trunc(s.Name, 14),
		fmtFloat(s.CurrentRPS),
		fmtU(s.TracesEmitted),
		fmtU(s.SpansEmitted),
		fmtU(s.LogsEmitted),
		fmtU(s.MetricsEmitted),
		fmt.Sprintf("%.1f", s.ErrorRate*100),
		fmt.Sprintf("%.0f", s.P50Ms),
		fmt.Sprintf("%.0f", s.P99Ms),
		fmtU(s.TracesDropped),
	}
}

func withName(s apitypes.ScenarioStats, name string) apitypes.ScenarioStats {
	s.Name = name
	return s
}

func (m *Model) renderFooter() string {
	hint := m.help.View(m)
	if m.lastErr != nil {
		return badStyle.Render("error: "+m.lastErr.Error()) + "\n" + hint
	}
	return hint
}

func (m *Model) footerHeight() int {
	if m.lastErr != nil {
		return 2
	}
	return 1
}

// statsBoxHeight is the rendered height of the stats panel: title + table header
// + one row per scenario + the TOTAL row, wrapped in the panel border.
func (m *Model) statsBoxHeight() int {
	rows := len(m.stats.Scenarios) + 1 // + TOTAL
	if !m.haveStats {
		rows = 1 // "waiting for stream…"
	}
	return 1 /*title*/ + 1 /*table header*/ + rows + 2 /*border*/
}

// ---- help.KeyMap: a focus-aware short help line in the footer ----

func (m *Model) ShortHelp() []key.Binding {
	b := []key.Binding{m.keys.Up, m.keys.Down, m.keys.Tab}
	if m.focus == focusScenarios {
		b = append(b, m.keys.Start, m.keys.Stop, m.keys.RPS, m.keys.Samp, m.keys.Err, m.keys.Diurnal)
	} else {
		b = append(b, m.keys.Toggle, m.keys.Inten)
	}
	return append(b, m.keys.Theme, m.keys.Quit)
}

func (m *Model) FullHelp() [][]key.Binding {
	return [][]key.Binding{m.ShortHelp()}
}

// ---- layout helpers ----

// boxWidth is the outer width of a full-width panel (header/stats/footer): the
// whole terminal. Passed to Style.Width, which sizes the bordered box.
func (m *Model) boxWidth() int {
	if m.width <= 0 {
		return 120
	}
	return m.width
}

// innerWidth is the text area inside a full-width panel: box minus the border
// (2) and horizontal padding (2). Content is clipped to this to avoid wrapping.
func (m *Model) innerWidth() int {
	w := m.boxWidth() - 4
	if w < 8 {
		w = 8
	}
	return w
}

// panelWidth is the outer width of each side-by-side panel (two panels plus a
// 2-column gap span the terminal).
func (m *Model) panelWidth() int {
	w := (m.boxWidth() - 2) / 2
	if w < 24 {
		w = 24
	}
	return w
}

// panelInnerWidth is the list content width inside a side panel (border +
// padding removed) so rows fill the box without wrapping.
func (m *Model) panelInnerWidth() int {
	w := m.panelWidth() - 4
	if w < 8 {
		w = 8
	}
	return w
}

// ---- formatting helpers ----

func labelVal(label, val string) string {
	return dimStyle.Render(label+"=") + textStyle.Render(val)
}

func diurnalTag(on bool) string {
	if on {
		return "diurnal"
	}
	return "flat"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func fmtFloat(f float64) string {
	if f == float64(int64(f)) {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprintf("%.1f", f)
}

func fmtU(v uint64) string {
	switch {
	case v >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(v)/1e6)
	case v >= 10_000:
		return fmt.Sprintf("%.1fk", float64(v)/1e3)
	default:
		return fmt.Sprintf("%d", v)
	}
}

func fmtDuration(seconds float64) string {
	s := int64(seconds)
	d := s / 86400
	s %= 86400
	h := s / 3600
	s %= 3600
	m := s / 60
	s %= 60
	switch {
	case d > 0:
		return fmt.Sprintf("%dd%dh%dm", d, h, m)
	case h > 0:
		return fmt.Sprintf("%dh%dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm%ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

func padRight(s string, n int) string {
	w := lipgloss.Width(s)
	if w >= n {
		return s
	}
	return s + strings.Repeat(" ", n-w)
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

// noWrap clips a (possibly styled) single line to width n so it never wraps and
// pushes the rest of the layout down.
func noWrap(s string, n int) string {
	return lipgloss.NewStyle().MaxWidth(n).Render(s)
}
