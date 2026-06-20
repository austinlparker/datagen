// Package client is the typed Go client for the daemon's control API, shared by
// the ctl CLI and the TUI so both speak the exact same contract.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/austin/datagen/internal/apitypes"
)

// Client talks to a datagen daemon over HTTP.
type Client struct {
	base string
	hc   *http.Client
}

// New returns a client for the given control-API address (host:port).
func New(addr string) *Client {
	base := addr
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "http://" + base
	}
	return &Client{base: strings.TrimRight(base, "/"), hc: &http.Client{Timeout: 10 * time.Second}}
}

func (c *Client) Status() (apitypes.Status, error) {
	var s apitypes.Status
	err := c.do(http.MethodGet, "/v1/status", nil, &s)
	return s, err
}

func (c *Client) Scenarios() ([]apitypes.ScenarioInfo, error) {
	var s []apitypes.ScenarioInfo
	err := c.do(http.MethodGet, "/v1/scenarios", nil, &s)
	return s, err
}

func (c *Client) Start(name string, k *apitypes.Knobs) (apitypes.ScenarioInfo, error) {
	var info apitypes.ScenarioInfo
	err := c.do(http.MethodPost, "/v1/scenarios/"+name+"/start", apitypes.StartRequest{Knobs: k}, &info)
	return info, err
}

func (c *Client) Stop(name string) (apitypes.ScenarioInfo, error) {
	var info apitypes.ScenarioInfo
	err := c.do(http.MethodPost, "/v1/scenarios/"+name+"/stop", nil, &info)
	return info, err
}

func (c *Client) SetKnobs(name string, patch apitypes.KnobsPatch) (apitypes.Knobs, error) {
	var k apitypes.Knobs
	err := c.do(http.MethodPost, "/v1/scenarios/"+name+"/knobs", patch, &k)
	return k, err
}

func (c *Client) Stats() (apitypes.Stats, error) {
	var s apitypes.Stats
	err := c.do(http.MethodGet, "/v1/stats", nil, &s)
	return s, err
}

// Shutdown asks the daemon to stop gracefully.
func (c *Client) Shutdown() error {
	return c.do(http.MethodPost, "/v1/shutdown", nil, nil)
}

func (c *Client) Faults() ([]apitypes.Fault, error) {
	var f []apitypes.Fault
	err := c.do(http.MethodGet, "/v1/faults", nil, &f)
	return f, err
}

func (c *Client) SetFault(name string, req apitypes.SetFaultRequest) (apitypes.Fault, error) {
	var f apitypes.Fault
	err := c.do(http.MethodPost, "/v1/faults/"+name, req, &f)
	return f, err
}

// StreamStats consumes the SSE stats stream, invoking fn for each snapshot until
// ctx is cancelled or the connection drops.
func (c *Client) StreamStats(ctx context.Context, fn func(apitypes.Stats)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/stats/stream", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	hc := &http.Client{} // no timeout: long-lived stream
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var s apitypes.Stats
		if json.Unmarshal([]byte(data), &s) == nil {
			fn(s)
		}
	}
	return sc.Err()
}

func (c *Client) do(method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("contacting daemon at %s: %w", c.base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var apiErr apitypes.APIError
		raw, _ := io.ReadAll(resp.Body)
		if json.Unmarshal(raw, &apiErr) == nil && apiErr.Error != "" {
			return fmt.Errorf("%s: %s", resp.Status, apiErr.Error)
		}
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}
