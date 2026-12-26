package game

import (
	"slices"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Homes: a player's next person appears at the bed they built last, while it
// stands in a closed room. The engine knows beds and rooms but not whose a bed
// is; that is kept here, in the session. The engine only sees a join that names
// a cell, and the input log records it.

// homes remembers the rooms of the latest tick. They depend only on what stands
// where, so they are kept until something is built or taken down.
type homes struct {
	rooms    *sim.Rooms
	standing []sim.EntityID
	safe     map[sim.EntityID]bool // beds looked up since
}

func (h *homes) update(config sim.WorldConfig, state sim.WorldState) {
	// A structure never moves or changes kind, so the same IDs are the same
	// rooms.
	if h.rooms != nil && slices.Equal(h.standing, state.StructureIDs) {
		return
	}
	h.rooms, h.standing, h.safe = sim.NewRooms(config, state), state.StructureIDs, map[sim.EntityID]bool{}
}

// bedAt returns the bed in a cell, or zero.
func bedAt(state sim.WorldState, p sim.Position) sim.EntityID {
	for _, id := range slices.Backward(state.StructureIDs) { // it was just built
		if st := state.Structures[id]; st.Position == p && st.Kind == sim.StructureBed {
			return id
		}
	}
	return 0
}

// bedOf describes the player's bed, or returns nil when they have none. The
// caller holds s.mu.
func (s *Server) bedOf(ses *session) *bedJSON {
	bed, ok := s.state.Structures[ses.bed]
	if !ok {
		return nil
	}
	safe, known := s.homes.safe[bed.ID]
	if !known {
		safe = s.homes.rooms.At(bed.Position) != nil
		s.homes.safe[bed.ID] = safe
	}
	return &bedJSON{X: bed.Position.X, Y: bed.Position.Y, Safe: safe}
}

// spawnCell picks where a player's new person should appear: in their bed if it
// is in a room, or on the nearest free cell of that room, and without such a bed
// in the village. It returns nil to leave it to the engine, when there is no
// room or no village. given holds the cells already picked this tick. The
// caller holds s.mu.
func (s *Server) spawnCell(g ground, ses *session, given map[sim.Position]bool) *sim.Position {
	bed := s.bedOf(ses)
	if bed == nil || !bed.Safe {
		if len(s.crews) > 0 {
			if _, shut := s.crews[0].owes(ses.player); shut {
				return nil // the village does not take them in
			}
		}
		return s.villages.spawn(g, given)
	}
	return g.freeCell(s.homes.rooms.At(sim.Position{X: bed.X, Y: bed.Y}), given)
}

// freeCell returns the first of cells with room for a person, and adds it to
// given.
func (g ground) freeCell(cells []sim.Position, given map[sim.Position]bool) *sim.Position {
	for _, p := range cells {
		if !given[p] && !g.blocked(p) && !g.has(p, viewCreature) {
			given[p] = true
			return &p
		}
	}
	return nil
}
