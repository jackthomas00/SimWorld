package game

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Wire types. Positions and IDs use the engine's values; everything else is
// shaped for the client.

type tickJSON struct {
	Tick       sim.Tick        `json:"tick"`
	Hash       string          `json:"hash"`
	Width      int32           `json:"width"`
	Height     int32           `json:"height"`
	Creatures  []creatureJSON  `json:"creatures"`
	Plants     []plantJSON     `json:"plants"`
	Structures []structureJSON `json:"structures"`
}

type creatureJSON struct {
	ID         sim.EntityID   `json:"id"`
	Kind       sim.EntityKind `json:"kind"`
	X          int32          `json:"x"`
	Y          int32          `json:"y"`
	Energy     int64          `json:"energy"`
	Health     int32          `json:"health"`
	Controller sim.PlayerID   `json:"controller,omitempty"`
}

type plantJSON struct {
	ID     sim.EntityID `json:"id"`
	X      int32        `json:"x"`
	Y      int32        `json:"y"`
	Energy int64        `json:"energy"`
}

type structureJSON struct {
	ID   sim.EntityID      `json:"id"`
	Kind sim.StructureKind `json:"kind"`
	X    int32             `json:"x"`
	Y    int32             `json:"y"`
	// Wood, Stone and Food are what it holds. Zero is left out.
	Wood  int64 `json:"wood,omitempty"`
	Stone int64 `json:"stone,omitempty"`
	Food  int64 `json:"food,omitempty"`
}

type youJSON struct {
	Tick     sim.Tick      `json:"tick"`
	Player   sim.PlayerID  `json:"player"`
	Creature sim.EntityID  `json:"creature,omitempty"`
	Outcomes []outcomeJSON `json:"outcomes,omitempty"`
	Bites    []biteJSON    `json:"bites,omitempty"`
	// Died says why the player's person died this tick: "predator" or
	// "hunger". The next one comes after Options.RespawnTicks.
	Died string `json:"died,omitempty"`
	// Lived is how many ticks that person lasted.
	Lived sim.Tick `json:"lived,omitempty"`
	// Bed is where the player's next person appears, if it is in a room.
	Bed *bedJSON `json:"bed,omitempty"`
	// Villages is how the villages are doing, in the order of the terrain.
	Villages []villageJSON `json:"villages,omitempty"`
	// Minds is what the villagers in the window make of the player. Those who
	// neither see them nor think anything of them are left out.
	Minds []mindJSON `json:"minds,omitempty"`
	// Shut are the cells next to the player that a village keeps them out of.
	Shut []sim.Position `json:"shut,omitempty"`
}

// villageJSON is what is in a village's store, and how many villagers live off
// it.
type villageJSON struct {
	People int   `json:"people"`
	Food   int64 `json:"food"`
	Wood   int64 `json:"wood"`
	Stone  int64 `json:"stone"`
	// Days is how long the food lasts the villagers, in tenths of a day.
	Days int64 `json:"days"`
	// Price is how much food the village gives or takes for a stone.
	Price int64 `json:"price"`
	// WoodPrice is the same for a piece of wood.
	WoodPrice int64 `json:"woodPrice"`
	// Asks is what one wood or stone costs the player in the shop, Usual what it
	// costs a stranger, and Pays what the shop gives for one.
	Asks  goodsJSON `json:"asks"`
	Usual goodsJSON `json:"usual"`
	Pays  goodsJSON `json:"pays"`
	// Keeper is who trades at the store now, and zero while nobody does.
	Keeper sim.EntityID `json:"keeper,omitempty"`
	// Owed is the food, or as much in other goods, the player must bring before
	// nobody holds a theft against them, and Shut whether they are shut out.
	Owed int64 `json:"owed,omitempty"`
	Shut bool  `json:"shut,omitempty"`
	// Closed is whether the keeper does not trade with the player over it.
	Closed bool `json:"closed,omitempty"`
}

// goodsJSON is what goods are worth in food.
type goodsJSON struct {
	Wood  int64 `json:"wood"`
	Stone int64 `json:"stone"`
}

// bedJSON is the bed a player built last, while it stands.
type bedJSON struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
	// Safe is whether it is in a closed room. Their next person appears there
	// only then.
	Safe bool `json:"safe,omitempty"`
}

// biteJSON is a predator biting this player's person.
type biteJSON struct {
	By     sim.EntityID `json:"by"`
	Killed bool         `json:"killed,omitempty"`
}

// outcomeJSON is what happened to one input. Accepted means the action
// happened; otherwise Result is the reason it did not.
type outcomeJSON struct {
	Input    string `json:"input"`
	Result   string `json:"result"`
	Accepted bool   `json:"accepted"`
	// What a feeding or gather was aimed at, and the energy, wood
	// or stone it brought.
	Target sim.EntityID `json:"target,omitempty"`
	Gained int64        `json:"gained,omitempty"`
	// Seen names the villagers who saw the player use their store.
	Seen string `json:"seen,omitempty"`
	// Stone is whether a gather brought stone and not wood, and Food whether it
	// brought food.
	Stone bool `json:"stone,omitempty"`
	Food  bool `json:"food,omitempty"`
}

type joinJSON struct {
	Token  string       `json:"token"`
	Player sim.PlayerID `json:"player"`
}

// feedRequest names a plant and how much of it to eat, or a herbivore, which
// is eaten whole: Amount is then ignored. Eating a plant takes standing
// still, so in a tick with a move it is dropped.
type feedRequest struct {
	Target sim.EntityID `json:"target"`
	Amount int64        `json:"amount"`
}

// gatherRequest names the tree or wall to take wood from, or the plant to
// harvest.
type gatherRequest struct {
	Target sim.EntityID `json:"target"`
}

// storeRequest names a store and what to put in, or with negative amounts what
// to take out.
type storeRequest struct {
	Target sim.EntityID `json:"target"`
	Food   int64        `json:"food"`
	Wood   int64        `json:"wood"`
	Stone  int64        `json:"stone"`
	// Swap pays for the wood or stone with food at the village's price, or gets
	// food for it. Food must then be zero: the server works it out.
	Swap bool `json:"swap,omitempty"`
}

// buildRequest names the cell to build on, and whether something other than
// a wall goes there.
type buildRequest struct {
	X      int32 `json:"x"`
	Y      int32 `json:"y"`
	Door   bool  `json:"door,omitempty"`
	Bed    bool  `json:"bed,omitempty"`
	Hearth bool  `json:"hearth,omitempty"`
}

func (b buildRequest) intent(actor sim.EntityID) sim.BuildIntent {
	kind := sim.StructureWall
	switch {
	case b.Door:
		kind = sim.StructureDoor
	case b.Bed:
		kind = sim.StructureBed
	case b.Hearth:
		kind = sim.StructureHearth
	}
	return sim.BuildIntent{ActorID: actor, To: sim.Position{X: b.X, Y: b.Y}, Kind: kind}
}

// inputRequest is one POST /game/input. Each field is optional; a field
// replaces any earlier input of the same kind queued for the next tick.
type inputRequest struct {
	Move *sim.Position `json:"move"`
	Feed *feedRequest  `json:"feed"`
	// A person does one of these in a tick. The last one sent wins.
	Gather *gatherRequest `json:"gather"`
	Build  *buildRequest  `json:"build"`
	Plant  *sim.Position  `json:"plant"`
	Store  *storeRequest  `json:"store"`
	Make   bool           `json:"make"` // a tool
	Hold   *holdRequest   `json:"hold"` // the keys held, until the next hold
}

const maxInputBytes = 4 << 10

// Handler serves the game API:
//
//	POST /game/join      start a session; returns {"token", "player"}
//	POST /game/input     queue a move, feed, gather, build, plant, store or make for the
//	                     next tick, or say which keys are held from now on (bearer token)
//	POST /game/leave     remove the person and end the session (bearer token)
//	GET  /game/events    server-sent events: "tick" (the world) and "you"
//	                     (this player) after every tick (?token=, because
//	                     EventSource cannot send headers)
//	GET  /game/session   this session's player and creature (bearer token),
//	                     or 401 once it has ended
//	GET  /game/rules     what clients need of the world's rules (see playRules)
//	GET  /game/terrain   where the world's water and rock are (see terrainJSON)
//	GET  /game/state     the latest tick, as JSON
//	GET  /game/stats     the server's running totals (see Stats)
//	GET  /               the browser client
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", clientHandler())
	mux.HandleFunc("GET /game/session", s.handleSession)
	mux.HandleFunc("POST /game/join", s.handleJoin)
	mux.HandleFunc("POST /game/input", s.handleInput)
	mux.HandleFunc("POST /game/leave", s.handleLeave)
	mux.HandleFunc("GET /game/events", s.handleEvents)
	mux.HandleFunc("GET /game/rules", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.rules)
	})
	mux.HandleFunc("GET /game/terrain", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.terrain)
	})
	mux.HandleFunc("GET /game/state", s.handleState)
	mux.HandleFunc("GET /game/stats", s.handleStats)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func bearer(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}

func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	ses, err := s.join()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, joinJSON{Token: ses.token, Player: ses.player})
}

func (s *Server) handleInput(w http.ResponseWriter, r *http.Request) {
	var req inputRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxInputBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("decode input: %w", err))
		return
	}
	work := 0
	for _, asked := range []bool{req.Gather != nil, req.Build != nil, req.Plant != nil, req.Store != nil, req.Make} {
		if asked {
			work++
		}
	}
	named := req.Move != nil || req.Feed != nil || work > 0
	if !named && req.Hold == nil {
		writeError(w, http.StatusBadRequest, errors.New("input has no move, feed, gather, build, plant, store, make or hold"))
		return
	}
	if work > 1 {
		writeError(w, http.StatusBadRequest, errors.New("input has more than one gather, build, plant, store or make"))
		return
	}
	if b := req.Build; b != nil && (b.Door && b.Bed || b.Door && b.Hearth || b.Bed && b.Hearth) {
		writeError(w, http.StatusBadRequest, errors.New("build names more than one thing"))
		return
	}
	if req.Hold != nil {
		if err := req.Hold.validate(); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	ses, ok := s.session(bearer(r))
	if !ok {
		writeError(w, http.StatusUnauthorized, errNoSession)
		return
	}
	// Held keys outlast a death, so they count without a person too.
	if req.Hold != nil {
		ses.hold.update(*req.Hold)
		ses.lastSeen = s.frameTick
	}
	if ses.creature == 0 && named {
		writeError(w, http.StatusConflict, errors.New("no person yet: one appears at the next tick with a free cell"))
		return
	}
	if req.Move != nil {
		ses.move = req.Move
	}
	if req.Feed != nil {
		ses.feed = req.Feed
	}
	if work > 0 {
		ses.gather, ses.build, ses.plant, ses.store, ses.craft = req.Gather, req.Build, req.Plant, req.Store, req.Make
	}
	ses.lastSeen = s.frameTick
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleLeave(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ses, ok := s.session(bearer(r))
	if !ok {
		writeError(w, http.StatusUnauthorized, errNoSession)
		return
	}
	ses.leaving = true
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ses, ok := s.session(bearer(r))
	if !ok {
		writeError(w, http.StatusUnauthorized, errNoSession)
		return
	}
	writeJSON(w, http.StatusOK, youJSON{Tick: s.frameTick, Player: ses.player, Creature: ses.creature, Bed: s.bedOf(ses), Villages: s.stock()})
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	state := s.world.State()
	data, err := worldJSON(s.world.Config(), state, state.Hash())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}

	s.mu.Lock()
	ses, ok := s.session(r.URL.Query().Get("token"))
	if !ok {
		s.mu.Unlock()
		writeError(w, http.StatusUnauthorized, errNoSession)
		return
	}
	sub := &subscriber{s: ses, ch: make(chan push, 1)}
	// Start with the latest tick, so a reloaded page has its window at once.
	sub.ch <- push{s.view, ses.creature, s.youEvent(ses)}
	s.subs[sub] = struct{}{}
	ses.streams++
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.subs, sub)
		ses.streams--
		ses.lastSeen = s.frameTick // the idle clock starts when the last stream closes
		s.mu.Unlock()
	}()

	v := newViewer(s.opts.ViewRadius, s.opts.FullUpdates)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	for {
		select {
		case <-r.Context().Done():
			return
		case b, open := <-sub.ch:
			if !open {
				return // the session ended
			}
			start := time.Now()
			event := v.event(b.view, b.creature)
			s.encodeNanos.Add(uint64(time.Since(start)))
			s.eventsSent.Add(1)
			s.eventBytes.Add(uint64(len(event)))
			if _, err := w.Write(event); err != nil {
				return
			}
			if _, err := w.Write(b.you); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
