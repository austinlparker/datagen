package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/client"
)

// fixture drives a Model through resize + a full data refresh + a stats
// snapshot, returning the rendered frame.
func fixture(t *testing.T, w, h int) (*Model, string) {
	t.Helper()
	m := New("127.0.0.1:0", client.New("127.0.0.1:0"))

	step := func(msg tea.Msg) {
		next, _ := m.Update(msg)
		m = next.(*Model)
	}

	step(tea.WindowSizeMsg{Width: w, Height: h})
	step(refreshMsg{
		status: apitypes.Status{Version: "0.1.0", Endpoint: "localhost:8082", Protocol: "http", KeyMode: "environments", MetricDataset: "datagen-metrics"},
		scenarios: []apitypes.ScenarioInfo{
			{Name: "ntier-web", Running: true, Knobs: apitypes.Knobs{RPS: 5, SamplingRate: 1, ErrorIntensity: 1, Diurnal: true}},
			{Name: "llmagent", Knobs: apitypes.Knobs{RPS: 5, SamplingRate: 1, ErrorIntensity: 1, Diurnal: true}},
			{Name: "fanout-query", Knobs: apitypes.Knobs{RPS: 2, SamplingRate: 1, ErrorIntensity: 1, Diurnal: true}},
			{Name: "graphql-gateway", Knobs: apitypes.Knobs{RPS: 2, SamplingRate: 1, ErrorIntensity: 1, Diurnal: true}},
			{Name: "ci-pipeline", Knobs: apitypes.Knobs{RPS: 5, SamplingRate: 1, ErrorIntensity: 1, Diurnal: true}},
		},
		faults: []apitypes.Fault{
			{Name: "latency-spike", Intensity: 1},
			{Name: "error-burst", Intensity: 1},
			{Name: "bad-version-failure", Intensity: 1},
			{Name: "db-slow", Intensity: 1},
			{Name: "llm-rate-limit", Intensity: 1},
			{Name: "kafka-consumer-lag", Intensity: 1},
			{Name: "memory-leak", Intensity: 1},
		},
	})
	step(statsMsg(apitypes.Stats{
		Scenarios: []apitypes.ScenarioStats{
			{Name: "fanout-query", TracesEmitted: 4850, SpansEmitted: 1_300_000, LogsEmitted: 3550, MetricsEmitted: 9700, P50Ms: 226, P99Ms: 1163},
			{Name: "graphql-gateway", TracesEmitted: 102, SpansEmitted: 7776, LogsEmitted: 72, MetricsEmitted: 4026, P50Ms: 29, P99Ms: 130},
			{Name: "ci-pipeline", TracesEmitted: 14, SpansEmitted: 5233, LogsEmitted: 14, P50Ms: 14224, P99Ms: 21910},
		},
		Totals: apitypes.ScenarioStats{TracesEmitted: 4966, SpansEmitted: 1_300_000, LogsEmitted: 3636, MetricsEmitted: 13700},
	}))

	return m, m.View().Content
}

// TestNoOverflow is the core regression guard: at any terminal size the frame
// must fit within the reported width and height (the original bug pushed the
// footer and TOTAL row off the bottom).
func TestNoOverflow(t *testing.T) {
	sizes := []struct{ w, h int }{
		{120, 40}, // roomy
		{120, 24}, // standard
		{100, 16}, // short
		{80, 12},  // cramped
		{70, 8},   // tiny
	}
	for _, s := range sizes {
		_, frame := fixture(t, s.w, s.h)
		if gotH := lipgloss.Height(frame); gotH > s.h {
			t.Errorf("%dx%d: frame height %d exceeds terminal height %d", s.w, s.h, gotH, s.h)
		}
		for i, line := range strings.Split(frame, "\n") {
			if lw := lipgloss.Width(line); lw > s.w {
				t.Errorf("%dx%d: line %d width %d exceeds terminal width %d", s.w, s.h, i, lw, s.w)
			}
		}
	}
}

// TestSelectionVisible asserts the focused panel renders the high-visibility
// selection bar, and that focus is reflected in the delegates.
func TestSelectionVisible(t *testing.T) {
	m, frame := fixture(t, 120, 40)
	if !strings.Contains(frame, "▌") {
		t.Error("expected a selection bar (▌) in the rendered frame")
	}
	if !m.scenDel.focused || m.faultDel.focused {
		t.Errorf("scenarios should start focused: scen=%v fault=%v", m.scenDel.focused, m.faultDel.focused)
	}
}

// key builds a printable key press; specials use the rune-less constructor.
func kpr(r rune) tea.KeyPressMsg   { return tea.KeyPressMsg{Code: r, Text: string(r)} }
func kspec(c rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: c} }

// TestThemeModal exercises the picker state machine: open, live-preview on
// cursor move, commit with enter, and revert with esc.
func TestThemeModal(t *testing.T) {
	m, _ := fixture(t, 120, 30)
	send := func(msg tea.Msg) { next, _ := m.Update(msg); m = next.(*Model) }

	if m.themeIdx != 0 {
		t.Fatalf("expected default theme index 0, got %d", m.themeIdx)
	}

	send(kpr('t'))
	if !m.showThemes {
		t.Fatal("expected modal open after 't'")
	}
	send(kpr('j'))
	send(kpr('j')) // cursor on themes[2]
	if m.themeCursor != 2 || m.themeIdx != 0 {
		t.Errorf("after preview: cursor=%d committed=%d (want 2, 0)", m.themeCursor, m.themeIdx)
	}
	send(kspec(tea.KeyEnter))
	if m.showThemes || m.themeIdx != 2 {
		t.Errorf("after enter: open=%v committed=%d (want closed, 2)", m.showThemes, m.themeIdx)
	}

	// Reopen, preview a different theme, then cancel — committed must not change.
	send(kpr('t'))
	send(kpr('k')) // cursor to themes[1]
	send(kspec(tea.KeyEscape))
	if m.showThemes || m.themeIdx != 2 {
		t.Errorf("after esc: open=%v committed=%d (want closed, 2)", m.showThemes, m.themeIdx)
	}
}

// TestFooterPresent confirms the help footer survives and stays on screen.
func TestFooterPresent(t *testing.T) {
	_, frame := fixture(t, 120, 24)
	if !strings.Contains(frame, "quit") {
		t.Error("expected the help footer (quit binding) to be visible")
	}
	if !strings.Contains(frame, "TOTAL") {
		t.Error("expected the TOTAL stats row to be visible")
	}
}
