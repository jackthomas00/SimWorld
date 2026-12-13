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

	// Each tick in four parts: the engine step, writing the log and any
	// checkpoint, building the tick's view (view.go), and handing it to
	// every subscriber.
	Step    Timing `json:"step_us"`
	Persist Timing `json:"persist_us"`
	Build   Timing `json:"build_us"`
	Push    Timing `json:"push_us"`

	// Each stream cuts and encodes its own events outside the tick.
	EventsSent  uint64  `json:"events_sent"`
	EventBytes  float64 `json:"event_bytes"` // mean size of a tick event
	EncodeMicro float64 `json:"encode_us"`   // mean time to encode one

	Sessions    int `json:"sessions"`
	Subscribers int `json:"subscribers"`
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
	if n := s.eventsSent.Load(); n > 0 {
		st.EventsSent = n
		st.EventBytes = float64(s.eventBytes.Load()) / float64(n)
		st.EncodeMicro = float64(s.encodeNanos.Load()) / float64(n) / 1e3
	}
	return st
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Stats())
}
