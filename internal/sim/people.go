package sim

import (
	"fmt"
	"slices"
)

// PersonRules configure people, the creatures players control. A person
// exists only while a player controls it: a join places one and a release
// removes it. The zero value is a world that takes no people.
type PersonRules struct {
	// Energy is what a new person starts with. Zero refuses every join. It
	// must be non-negative, and the other fields are checked only when it is
	// positive.
	Energy int64
	// Health is what a new person starts with and heals back to: how many
	// bites kill them. It must be positive.
	Health int32
	// HealEvery, when positive, is the number of ticks in which a wounded
	// person with at least HealAt energy heals one health. Both must be
	// non-negative. Zero HealEvery means wounds stay.
	HealEvery int32
	HealAt    int64
	// Bite is the most energy a person may request from a plant in one
	// feeding. It must be positive.
	Bite int64
	// Full, when positive, is the energy at which a person cannot eat, plants
	// or prey. One meal may carry it past this. Zero disables it.
	Full int64
	// SpawnClearance is the distance within which a new person should have no
	// predator. It gives way when no such cell is free. It must be between 0
	// and MaxSenseRadius.
	SpawnClearance int32
}

func (r PersonRules) validate() error {
	if r.Energy < 0 {
		return fmt.Errorf("person energy must be non-negative: %d", r.Energy)
	}
	if r.Energy == 0 {
		return nil
	}
	if r.Health <= 0 {
		return fmt.Errorf("person health must be positive: %d", r.Health)
	}
	if r.HealEvery < 0 || r.HealAt < 0 {
		return fmt.Errorf("person healing must be non-negative: every %d ticks at %d energy", r.HealEvery, r.HealAt)
	}
	if r.Bite <= 0 {
		return fmt.Errorf("person bite must be positive: %d", r.Bite)
	}
	if r.Full < 0 {
		return fmt.Errorf("person full level must be non-negative: %d", r.Full)
	}
	if r.SpawnClearance < 0 || r.SpawnClearance > MaxSenseRadius {
		return fmt.Errorf("person spawn clearance must be between 0 and %d: %d", MaxSenseRadius, r.SpawnClearance)
	}
	return nil
}

// healPeople gives one health to each wounded person whose turn it is and who
// has the energy, in CreatureIDs order. Turns come from the tick and the
// person's ID, so healing needs no state of its own.
func healPeople(state *WorldState, rules PersonRules) error {
	if rules.Energy == 0 || rules.HealEvery == 0 {
		return nil
	}
	if err := rules.validate(); err != nil {
		return err
	}
	for _, id := range state.CreatureIDs {
		c := state.Creatures[id]
		if c.Kind != KindPerson || !c.IsAlive() || c.Health >= rules.Health || c.Energy < rules.HealAt ||
			!takesTurn(state.Tick, id, rules.HealEvery) {
			continue
		}
		c.Health++
		c.Version++
		state.Creatures[id] = c
	}
	return nil
}

// takesTurn reports whether something an entity does once every so many ticks
// falls on this one. IDs spread the turns, so not everyone acts at once. An
// interval of 0 or 1 is every tick.
func takesTurn(tick Tick, id EntityID, every int32) bool {
	if every <= 1 {
		return true
	}
	n := uint64(every)
	return (uint64(tick)%n+uint64(id)%n)%n == 0
}

// spawnCells are the cells a new person may be placed on: those with no
// living creature, structure or water, each list in row-major order to start
// with. clear ones have no living predator within the clearance.
type spawnCells struct {
	clear, near []Position
	beds        map[Position]bool // beds nobody is in: only for a join that names one
}

func newSpawnCells(config WorldConfig, state WorldState, clearance int32) *spawnCells {
	const (
		open = iota
		nearby
		taken
	)
	s := &spawnCells{beds: map[Position]bool{}}
	world := worldRect(config)
	width := int(config.Width)
	marks := make([]uint8, width*int(config.Height))
	for _, id := range state.CreatureIDs {
		c := state.Creatures[id]
		if c.Kind != KindPredator || !c.IsAlive() {
			continue
		}
		for y := max(c.Position.Y-clearance, 0); y <= min(c.Position.Y+clearance, world.MaxY-1); y++ {
			for x := max(c.Position.X-clearance, 0); x <= min(c.Position.X+clearance, world.MaxX-1); x++ {
				marks[int(y)*width+int(x)] = nearby
			}
		}
	}
	for _, id := range state.CreatureIDs {
		if c := state.Creatures[id]; c.IsAlive() {
			marks[int(c.Position.Y)*width+int(c.Position.X)] = taken
		}
	}
	for _, id := range state.StructureIDs {
		st := state.Structures[id]
		at := int(st.Position.Y)*width + int(st.Position.X)
		if st.Kind == StructureBed && marks[at] != taken {
			s.beds[st.Position] = true
		}
		marks[at] = taken
	}

	if water := waterFor(config); water != nil {
		for i, wet := range water.wet {
			if wet {
				marks[i] = taken
			}
		}
	}

	for i, m := range marks {
		p := Position{X: int32(i % width), Y: int32(i / width)}
		switch m {
		case open:
			s.clear = append(s.clear, p)
		case nearby:
			s.near = append(s.near, p)
		}
	}
	return s
}

// claim takes p for a person whose join names it: a free cell or a free bed. It
// reports false when p is neither.
func (s *spawnCells) claim(p Position) bool {
	if s.beds[p] {
		delete(s.beds, p)
		return true
	}
	for _, list := range []*[]Position{&s.clear, &s.near} {
		if i := slices.Index(*list, p); i >= 0 {
			*list = slices.Delete(*list, i, i+1)
			return true
		}
	}
	return false
}

// take removes and returns the cell a draw picks: from the clear cells while
// there are any, then from the others. The last cell of the list takes the
// place of the one removed. It reports false when no cell is left.
func (s *spawnCells) take(draw uint32) (Position, bool) {
	list := &s.clear
	if len(*list) == 0 {
		list = &s.near
	}
	n := len(*list)
	if n == 0 {
		return Position{}, false
	}
	k := int(uint64(draw) % uint64(n))
	p := (*list)[k]
	(*list)[k] = (*list)[n-1]
	*list = (*list)[:n-1]
	return p, true
}
