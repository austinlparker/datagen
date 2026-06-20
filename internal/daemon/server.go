// Package daemon serves the control plane: a plain HTTP/JSON REST API (curl-
// and agent-friendly, zero codegen) plus an SSE live-stats stream. The TUI, the
// ctl CLI, the MCP server, and any AI agent are all clients of this surface.
package daemon

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/engine"
)

// Server adapts the engine to HTTP.
type Server struct {
	eng      *engine.Engine
	shutdown func() // triggers daemon shutdown; may be nil
}

// NewServer wraps an engine. shutdown is invoked by POST /v1/shutdown.
func NewServer(eng *engine.Engine, shutdown func()) *Server {
	return &Server{eng: eng, shutdown: shutdown}
}

// Handler builds the routed mux (Go 1.22 method+path patterns).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("POST /v1/shutdown", s.handleShutdown)
	mux.HandleFunc("GET /v1/status", s.handleStatus)
	mux.HandleFunc("GET /v1/scenarios", s.handleScenarios)
	mux.HandleFunc("POST /v1/scenarios/{name}/start", s.handleStart)
	mux.HandleFunc("POST /v1/scenarios/{name}/stop", s.handleStop)
	mux.HandleFunc("POST /v1/scenarios/{name}/knobs", s.handleKnobs)
	mux.HandleFunc("GET /v1/stats", s.handleStats)
	mux.HandleFunc("GET /v1/stats/stream", s.handleStatsStream)
	mux.HandleFunc("GET /v1/faults", s.handleFaults)
	mux.HandleFunc("POST /v1/faults/{name}", s.handleSetFault)
	return mux
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.Status())
}

func (s *Server) handleShutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "shutting down"})
	if s.shutdown != nil {
		go s.shutdown() // after the response flushes
	}
}

func (s *Server) handleScenarios(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.Scenarios())
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	var req apitypes.StartRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	info, err := s.eng.Start(r.PathValue("name"), req.Knobs)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	info, err := s.eng.Stop(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleKnobs(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var patch apitypes.KnobsPatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := s.eng.Info(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	merged := info.Knobs.Apply(patch)
	knobs, err := s.eng.SetKnobs(name, merged)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, knobs)
}

func (s *Server) handleStats(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.Stats())
}

func (s *Server) handleStatsStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	enc := json.NewEncoder(w)
	send := func() bool {
		if _, err := w.Write([]byte("data: ")); err != nil {
			return false
		}
		if err := enc.Encode(s.eng.Stats()); err != nil { // Encode writes the trailing \n
			return false
		}
		if _, err := w.Write([]byte("\n")); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if !send() {
		return
	}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
			if !send() {
				return
			}
		}
	}
}

func (s *Server) handleFaults(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.Faults())
}

func (s *Server) handleSetFault(w http.ResponseWriter, r *http.Request) {
	var req apitypes.SetFaultRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	f, err := s.eng.SetFault(r.PathValue("name"), req.Enabled, req.Intensity)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, apitypes.APIError{Error: msg})
}
