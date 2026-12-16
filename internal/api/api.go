// Package api serves the HTTP control API: create worlds, inspect them, step
// them, run and pause them, and save and restore checkpoints.
//
// Handlers never touch a world directly. Each world is owned by a
// scheduler.Runner, and every request becomes a command on that runner's
// goroutine, so reads see committed states only. See docs/control-api.md.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/scheduler"
	"github.com/jackthomas00/simworld/internal/sim"
)

const (
	// MaxBodyBytes bounds request bodies, checkpoints included.
	MaxBodyBytes = 64 << 20
	// MaxCells bounds width*height of a new world, because populating a
	// world allocates one entry per cell.
	MaxCells = 4 << 20
)

var (
	idPattern      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	errNotFound    = errors.New("world not found")
	errWorldExists = errors.New("world already exists")
	errBadRequest  = errors.New("bad request")
	errStepFailed  = errors.New("tick failed")
)

// Server holds the worlds and serves the API.
type Server struct {
	mu     sync.Mutex
	worlds map[string]*scheduler.Runner
	nextID int
	closed bool
}

func NewServer() *Server {
	return &Server{worlds: make(map[string]*scheduler.Runner)}
}

// Close stops every world. Requests made afterwards fail.
func (s *Server) Close() {
	s.mu.Lock()
	runners := make([]*scheduler.Runner, 0, len(s.worlds))
	for _, r := range s.worlds {
		runners = append(runners, r)
	}
	s.worlds = map[string]*scheduler.Runner{}
	s.closed = true
	s.mu.Unlock()

	for _, r := range runners {
		r.Close()
	}
}

// Handler returns the API routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/worlds", s.listWorlds)
	mux.HandleFunc("POST /v1/worlds", s.createWorld)
	mux.HandleFunc("GET /v1/worlds/{id}", s.withRunner(s.getWorld))
	mux.HandleFunc("DELETE /v1/worlds/{id}", s.deleteWorld)
	mux.HandleFunc("GET /v1/worlds/{id}/state", s.withRunner(s.getState))
	mux.HandleFunc("POST /v1/worlds/{id}/step", s.withRunner(s.stepWorld))
	mux.HandleFunc("POST /v1/worlds/{id}/start", s.withRunner(s.startWorld))
	mux.HandleFunc("POST /v1/worlds/{id}/resume", s.withRunner(s.startWorld))
	mux.HandleFunc("POST /v1/worlds/{id}/pause", s.withRunner(s.pauseWorld))
	mux.HandleFunc("GET /v1/worlds/{id}/checkpoint", s.withRunner(s.getCheckpoint))
	mux.HandleFunc("POST /v1/worlds/{id}/restore", s.withRunner(s.restoreWorld))
	return mux
}

// --- JSON shapes ---

type censusJSON struct {
	Plants          int   `json:"plants"`
	Herbivores      int   `json:"herbivores"`
	Predators       int   `json:"predators"`
	PlantEnergy     int64 `json:"plant_energy"`
	HerbivoreEnergy int64 `json:"herbivore_energy"`
	PredatorEnergy  int64 `json:"predator_energy"`
}

type statusJSON struct {
	ID         string          `json:"id"`
	Config     sim.WorldConfig `json:"config"`
	Tick       sim.Tick        `json:"tick"`
	Hash       string          `json:"hash"`
	Running    bool            `json:"running"`
	IntervalMS int64           `json:"interval_ms"`
	UntilTick  sim.Tick        `json:"until_tick,omitempty"`
	LastError  string          `json:"last_error,omitempty"`
	Census     censusJSON      `json:"census"`
}

func statusOf(st scheduler.Status) statusJSON {
	c := st.Census
	return statusJSON{
		ID:         st.ID,
		Config:     st.Config,
		Tick:       st.Tick,
		Hash:       st.Hash.String(),
		Running:    st.Running,
		IntervalMS: st.Interval.Milliseconds(),
		UntilTick:  st.Until,
		LastError:  st.LastError,
		Census: censusJSON{
			Plants: c.Plants, Herbivores: c.Herbivores, Predators: c.Predators,
			PlantEnergy: c.PlantEnergy, HerbivoreEnergy: c.HerbivoreEnergy, PredatorEnergy: c.PredatorEnergy,
		},
	}
}

type stateJSON struct {
	Status     statusJSON     `json:"status"`
	NextEntity sim.EntityID   `json:"next_entity"`
	Creatures  []sim.Creature `json:"creatures"`
	Plants     []sim.Plant    `json:"plants"`
	// Structures are the world's trees and walls.
	Structures []sim.Structure `json:"structures"`
}

type energyJSON struct {
	Plant     int64 `json:"plant"`
	Herbivore int64 `json:"herbivore"`
	Predator  int64 `json:"predator"`
}

// createRequest builds a world either from parameters, each overlaid on the
// defaults of sim.DefaultExperiment, or from a checkpoint file.
type createRequest struct {
	ID            string          `json:"id"`
	Config        json.RawMessage `json:"config"`
	Rules         json.RawMessage `json:"rules"`
	Behavior      json.RawMessage `json:"behavior"`
	InitialEnergy json.RawMessage `json:"initial_energy"`
	Checkpoint    json.RawMessage `json:"checkpoint"`
}

type stepRequest struct {
	Ticks *int `json:"ticks"`
}

type startRequest struct {
	IntervalMS int64    `json:"interval_ms"`
	UntilTick  sim.Tick `json:"until_tick"`
}

// --- handlers ---

func (s *Server) listWorlds(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	ids := make([]string, 0, len(s.worlds))
	for id := range s.worlds {
		ids = append(ids, id)
	}
	runners := make([]*scheduler.Runner, len(ids))
	slices.Sort(ids)
	for i, id := range ids {
		runners[i] = s.worlds[id]
	}
	s.mu.Unlock()

	out := make([]statusJSON, 0, len(runners))
	for _, runner := range runners {
		if runner == nil {
			continue // reserved by a create still in progress
		}
		st, err := runner.Status(r.Context())
		if errors.Is(err, scheduler.ErrClosed) {
			continue // deleted since the map was read
		}
		if err != nil {
			writeError(w, err)
			return
		}
		out = append(out, statusOf(st))
	}
	writeJSON(w, http.StatusOK, map[string]any{"worlds": out})
}

func (s *Server) createWorld(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	if err := decodeBody(w, r, &req, false); err != nil {
		writeError(w, err)
		return
	}
	if req.ID != "" && !idPattern.MatchString(req.ID) {
		writeError(w, fmt.Errorf("%w: id must match %s", errBadRequest, idPattern))
		return
	}

	id, release, err := s.reserve(req.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	world, err := buildWorld(id, req)
	if err != nil {
		release(nil)
		writeError(w, err)
		return
	}
	runner := scheduler.New(world)
	if err := release(runner); err != nil {
		runner.Close()
		writeError(w, err)
		return
	}

	st, err := runner.Status(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Location", "/v1/worlds/"+id)
	writeJSON(w, http.StatusCreated, statusOf(st))
}

// reserve claims id (or a generated one) while the world is built, so two
// concurrent creates cannot take the same ID. The returned func installs the
// runner, or frees the ID when given nil.
func (s *Server) reserve(id string) (string, func(*scheduler.Runner) error, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return "", nil, scheduler.ErrClosed
	}
	if id == "" {
		for {
			s.nextID++
			id = "w" + strconv.Itoa(s.nextID)
			if _, taken := s.worlds[id]; !taken {
				break
			}
		}
	} else if _, taken := s.worlds[id]; taken {
		return "", nil, fmt.Errorf("%w: %s", errWorldExists, id)
	}
	s.worlds[id] = nil // reserved

	return id, func(runner *scheduler.Runner) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if runner == nil || s.closed {
			delete(s.worlds, id)
			if s.closed {
				return scheduler.ErrClosed
			}
			return nil
		}
		s.worlds[id] = runner
		return nil
	}, nil
}

func buildWorld(id string, req createRequest) (*sim.World, error) {
	if len(req.Checkpoint) > 0 {
		if len(req.Config) > 0 || len(req.Rules) > 0 || len(req.Behavior) > 0 || len(req.InitialEnergy) > 0 {
			return nil, fmt.Errorf("%w: a checkpoint fixes config, rules, behavior and initial energy; send only id and checkpoint", errBadRequest)
		}
		cp, err := checkpoint.Decode(bytes.NewReader(req.Checkpoint))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		cp.ID = id
		world, err := sim.Restore(cp)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return world, nil
	}

	exp := sim.DefaultExperiment()
	// Region dimensions default to the world's, so a config that only sets
	// width and height is valid.
	config := exp.Config
	config.RegionWidth, config.RegionHeight = 0, 0
	energy := energyJSON{Plant: exp.Initial.Plant, Herbivore: exp.Initial.Herbivore, Predator: exp.Initial.Predator}
	for _, field := range []struct {
		name string
		raw  json.RawMessage
		into any
	}{
		{"config", req.Config, &config},
		{"rules", req.Rules, &exp.Rules},
		{"behavior", req.Behavior, &exp.Behavior},
		{"initial_energy", req.InitialEnergy, &energy},
	} {
		if err := overlay(field.raw, field.into); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", errBadRequest, field.name, err)
		}
	}
	if config.RegionWidth == 0 {
		config.RegionWidth = config.Width
	}
	if config.RegionHeight == 0 {
		config.RegionHeight = config.Height
	}
	if config.Width > 0 && config.Height > 0 && int64(config.Width)*int64(config.Height) > MaxCells {
		return nil, fmt.Errorf("%w: %dx%d exceeds %d cells", errBadRequest, config.Width, config.Height, MaxCells)
	}
	if err := exp.Behavior.Validate(); err != nil {
		return nil, fmt.Errorf("%w: behavior: %v", errBadRequest, err)
	}

	world, err := sim.NewPopulatedWorld(id, config,
		sim.InitialEnergy{Plant: energy.Plant, Herbivore: energy.Herbivore, Predator: energy.Predator},
		sim.WithRules(exp.Rules), sim.WithBehavior(exp.Behavior))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	return world, nil
}

// overlay decodes raw onto the defaults already in into, so omitted fields
// keep their default values.
func overlay(raw json.RawMessage, into any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(into)
}

func (s *Server) deleteWorld(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	runner := s.worlds[id]
	if runner != nil {
		delete(s.worlds, id)
	}
	s.mu.Unlock()

	if runner == nil {
		writeError(w, fmt.Errorf("%w: %s", errNotFound, id))
		return
	}
	runner.Close()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) withRunner(h func(http.ResponseWriter, *http.Request, *scheduler.Runner)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		runner := s.worlds[id]
		s.mu.Unlock()
		if runner == nil {
			writeError(w, fmt.Errorf("%w: %s", errNotFound, id))
			return
		}
		h(w, r, runner)
	}
}

func (s *Server) getWorld(w http.ResponseWriter, r *http.Request, runner *scheduler.Runner) {
	st, err := runner.Status(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, statusOf(st))
}

func (s *Server) getState(w http.ResponseWriter, r *http.Request, runner *scheduler.Runner) {
	state, st, err := runner.State(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	out := stateJSON{
		Status:     statusOf(st),
		NextEntity: state.NextEntity,
		Creatures:  make([]sim.Creature, 0, len(state.CreatureIDs)),
		Plants:     make([]sim.Plant, 0, len(state.PlantIDs)),
		Structures: make([]sim.Structure, 0, len(state.StructureIDs)),
	}
	for _, id := range state.CreatureIDs {
		out.Creatures = append(out.Creatures, state.Creatures[id])
	}
	for _, id := range state.PlantIDs {
		out.Plants = append(out.Plants, state.Plants[id])
	}
	for _, id := range state.StructureIDs {
		out.Structures = append(out.Structures, state.Structures[id])
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) stepWorld(w http.ResponseWriter, r *http.Request, runner *scheduler.Runner) {
	var req stepRequest
	if err := decodeBody(w, r, &req, true); err != nil {
		writeError(w, err)
		return
	}
	ticks := 1
	if req.Ticks != nil {
		ticks = *req.Ticks
	}
	st, err := runner.Step(r.Context(), ticks)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, statusOf(st))
	case st.ID == "" || isControlError(err):
		writeError(w, err)
	default:
		// A tick failed. Earlier ticks of this request may have committed,
		// so report where the world stands.
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":  fmt.Errorf("%w: %w", errStepFailed, err).Error(),
			"status": statusOf(st),
		})
	}
}

func (s *Server) startWorld(w http.ResponseWriter, r *http.Request, runner *scheduler.Runner) {
	var req startRequest
	if err := decodeBody(w, r, &req, true); err != nil {
		writeError(w, err)
		return
	}
	if req.IntervalMS < 0 {
		writeError(w, fmt.Errorf("%w: interval_ms must be non-negative: %d", errBadRequest, req.IntervalMS))
		return
	}
	st, err := runner.Start(r.Context(), scheduler.StartOptions{
		Interval: time.Duration(req.IntervalMS) * time.Millisecond,
		Until:    req.UntilTick,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, statusOf(st))
}

func (s *Server) pauseWorld(w http.ResponseWriter, r *http.Request, runner *scheduler.Runner) {
	st, err := runner.Pause(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, statusOf(st))
}

func (s *Server) getCheckpoint(w http.ResponseWriter, r *http.Request, runner *scheduler.Runner) {
	cp, err := runner.Checkpoint(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	var buf bytes.Buffer
	if err := checkpoint.Encode(&buf, cp); err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="%s-%d.json"`, cp.ID, cp.State.Tick))
	w.WriteHeader(http.StatusOK)
	w.Write(buf.Bytes())
}

func (s *Server) restoreWorld(w http.ResponseWriter, r *http.Request, runner *scheduler.Runner) {
	cp, err := checkpoint.Decode(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		writeError(w, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	st, err := runner.Restore(r.Context(), cp)
	if err != nil && !isControlError(err) {
		// The checkpoint decoded but its state or config is invalid.
		err = fmt.Errorf("%w: %v", errBadRequest, err)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, statusOf(st))
}

// --- helpers ---

// decodeBody decodes a JSON request body into v, rejecting unknown fields and
// trailing data. With optional set, an empty body leaves v unchanged.
func decodeBody(w http.ResponseWriter, r *http.Request, v any, optional bool) error {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		return fmt.Errorf("%w: read body: %v", errBadRequest, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		if optional {
			return nil
		}
		return fmt.Errorf("%w: empty body", errBadRequest)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", errBadRequest, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: unexpected data after JSON body", errBadRequest)
	}
	return nil
}

// isControlError reports whether err comes from the runner or the request
// rather than from the simulation.
func isControlError(err error) bool {
	return errors.Is(err, scheduler.ErrRunning) || errors.Is(err, scheduler.ErrClosed) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, errBadRequest), errors.Is(err, scheduler.ErrInvalidTicks),
		errors.Is(err, scheduler.ErrUntilReached):
		return http.StatusBadRequest
	case errors.Is(err, errNotFound), errors.Is(err, scheduler.ErrClosed):
		return http.StatusNotFound
	case errors.Is(err, errWorldExists), errors.Is(err, scheduler.ErrRunning),
		errors.Is(err, sim.ErrCustomGenerator):
		return http.StatusConflict
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

func writeError(w http.ResponseWriter, err error) {
	writeJSON(w, statusFor(err), map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
