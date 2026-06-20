package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/client"
)

// Run builds the client, creates the program, starts the live-stats stream
// goroutine, and runs the TUI. It blocks until the user quits.
func Run(addr string) error {
	c := client.New(addr)

	ctx, cancel := context.WithCancel(context.Background())

	m := New(addr, c)
	p := tea.NewProgram(m, tea.WithContext(ctx))

	// Live stats: subscribe to the SSE stream in a goroutine, pushing snapshots
	// into the program via Send. Reconnect with a short backoff until ctx is
	// cancelled (on quit).
	go streamStats(ctx, c, p)

	_, err := p.Run()
	cancel()
	return err
}

// streamStats keeps an SSE subscription alive, forwarding each snapshot as a
// statsMsg and reconnecting on drop until ctx is done.
func streamStats(ctx context.Context, c *client.Client, p *tea.Program) {
	for {
		if ctx.Err() != nil {
			return
		}
		err := c.StreamStats(ctx, func(s apitypes.Stats) {
			p.Send(statsMsg(s))
		})
		if ctx.Err() != nil {
			return
		}
		// Stream dropped (or never connected). Tell the UI, back off, retry.
		p.Send(streamDownMsg{err: err})
		select {
		case <-ctx.Done():
			return
		case <-time.After(streamBackoff):
		}
	}
}
