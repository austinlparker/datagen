package emit

import (
	"fmt"
	"os"
	"sync"
	"time"
)

// throttledHandler coalesces OTel export errors so a persistent failure (e.g. a
// missing API key 401 on every batch) becomes one summary line every few seconds
// instead of a stderr flood. All three signal pipelines funnel their export
// errors through the global OTel error handler.
type throttledHandler struct {
	interval  time.Duration
	mu        sync.Mutex
	count     int
	lastMsg   string
	lastFlush time.Time
}

func newThrottledHandler() *throttledHandler {
	return &throttledHandler{interval: 3 * time.Second}
}

func (h *throttledHandler) Handle(err error) {
	if err == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.count++
	h.lastMsg = err.Error()
	if !h.lastFlush.IsZero() && time.Since(h.lastFlush) < h.interval {
		return
	}
	if h.count == 1 {
		fmt.Fprintf(os.Stderr, "otel export error: %s\n", h.lastMsg)
	} else {
		fmt.Fprintf(os.Stderr, "otel export error (%d occurrences): %s\n", h.count, h.lastMsg)
	}
	h.count = 0
	h.lastFlush = time.Now()
}
