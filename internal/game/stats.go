package game

import (
	"net/http"
	"time"
)

// Stats are the server's running totals, for load tests (cmd/simworld-bots).
// Durations are in microseconds so the JSON stays readable.
type Stats struct {
	Ticks uint64 `json:"ticks"`
	// LateTicks are ticks that ended after the next one was due. The
	// ticker drops the ticks it could not deliver, so a server that is
	// late runs below its rate instead of falling ever further behind.
	LateTicks uint64 `json:"late_ticks"`

	// Each tick in three parts: the engine step, writing the log and any
	// checkpoint, and encoding and handing events to every subscriber.
	Step    Timing `json:"step_us"`
	Persist Timing `json:"persist_us"`
	Push    Timing `json:"push_us"`

	// FrameBytes is the size of the shared tick event, which every
	// subscriber receives each tick along with a small per-player event.
	FrameBytes  Timing `json:"frame_bytes"`
	Sessions    int    `json:"sessions"`
	Subscribers int    `json:"subscribers"`
	// DroppedEvents counts tick events a subscriber had not read by the
	// next tick, replaced by the newer one.
	DroppedEvents uint64 `json:"dropped_events"`
}

// Timing summarizes one quantity over every tick.
type Timing struct {
	Last  int64   `json:"last"`
	Mean  float64 `json:"mean"`
	Max   int64   `json:"max"`
	total int64
	n     int64
}

func (t *Timing) add(v int64) {
	t.Last = v
	t.total += v
	t.n++
	t.Mean = float64(t.total) / float64(t.n)
	t.Max = max(t.Max, v)
}

func micros(d time.Duration) int64 { return d.Microseconds() }

// Stats returns a copy of the running totals.
func (s *Server) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stats
	st.Sessions = len(s.sessions)
	st.Subscribers = len(s.subs)
	return st
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Stats())
}
