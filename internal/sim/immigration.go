package sim

import "fmt"

// MaxImmigrantsPerTick bounds the per-tick work spent on immigration.
const MaxImmigrantsPerTick = 1 << 10

// ImmigrationRules give each creature kind a population floor. Below it,
// creatures of that kind arrive from outside the world, so a kind that dies
// out comes back the way sprouting brings back plants. The zero value
// disables immigration.
type ImmigrationRules struct {
	Herbivore Immigration
	Predator  Immigration
}

// Immigration configures arrivals for one creature kind.
type Immigration struct {
	// Floor enables immigration when positive: while fewer than Floor
	// creatures of the kind are alive, up to PerTick arrive each tick. It
	// must be non-negative.
	Floor int32
	// PerTick is the most creatures that try to arrive in one tick. It must
	// be between 1 and MaxImmigrantsPerTick when Floor is positive.
	PerTick int32
	// Energy is each immigrant's starting energy. It must be positive when
	// Floor is positive.
	Energy int64
}

func (r Immigration) validate(kind string) error {
	if r.Floor < 0 {
		return fmt.Errorf("%s immigration floor must be non-negative: %d", kind, r.Floor)
	}
	if r.Floor == 0 {
		return nil
	}
	if r.PerTick < 1 || r.PerTick > MaxImmigrantsPerTick {
		return fmt.Errorf("%s immigrants per tick must be between 1 and %d: %d", kind, MaxImmigrantsPerTick, r.PerTick)
	}
	if r.Energy <= 0 {
		return fmt.Errorf("%s immigrant energy must be positive: %d", kind, r.Energy)
	}
	return nil
}

func (r ImmigrationRules) validate() error {
	if err := r.Herbivore.validate("herbivore"); err != nil {
		return err
	}
	return r.Predator.validate("predator")
}

// applyImmigration runs after plant placement in the environment phase. For
// each kind, herbivores first, it counts the kind's living creatures; if
// there are fewer than Floor, it tries min(PerTick, Floor-count) arrivals.
// Each arrival draws exactly two values, X then Y, from the kind's stream
// (actor 0, DecisionKindImmigration, the kind as ordinal) and lands on that
// cell unless a structure, a living creature, or an earlier arrival this
// tick, holds it, or it is in a closed room.
// Like seedlings, arrivals are selected first and created only after their
// IDs are proven free, in selection order.
func applyImmigration(config WorldConfig, state *WorldState, rules ImmigrationRules) error {
	if err := rules.validate(); err != nil {
		return err
	}
	if rules.Herbivore.Floor == 0 && rules.Predator.Floor == 0 {
		return nil
	}

	occupancy, err := livingOccupancy(state)
	if err != nil {
		return err
	}
	structures := newStructureCells(config, state)
	var rooms *Rooms
	living := map[EntityKind]int64{}
	for _, id := range state.CreatureIDs {
		if c := state.Creatures[id]; c.IsAlive() {
			living[c.Kind]++
		}
	}

	type arrival struct {
		kind   EntityKind
		to     Position
		energy int64
	}
	var selected []arrival
	for _, k := range []struct {
		kind EntityKind
		r    Immigration
	}{{KindHerbivore, rules.Herbivore}, {KindPredator, rules.Predator}} {
		missing := int64(k.r.Floor) - living[k.kind]
		if missing <= 0 {
			continue
		}
		tries := min(missing, int64(k.r.PerTick))
		rng := NewDecisionRandom(config.Seed, state.Tick, 0, DecisionKindImmigration, uint64(k.kind))
		for range tries {
			x := rng.Uint32() % uint32(config.Width)
			y := rng.Uint32() % uint32(config.Height)
			to := Position{X: int32(x), Y: int32(y)}
			if _, taken := occupancy[to]; taken || structures.filled(to) {
				continue
			}
			// They wander in, and nobody wanders into a closed room. Without
			// this a predator would now and then appear inside someone's home.
			if rooms == nil {
				rooms = newRooms(config, structures)
			}
			if len(structures.kinds) > 0 && rooms.At(to) != nil {
				continue
			}
			occupancy[to] = 0
			selected = append(selected, arrival{kind: k.kind, to: to, energy: k.r.Energy})
		}
	}

	if err := checkIDAllocation(state, len(selected)); err != nil {
		return fmt.Errorf("immigration: %w", err)
	}
	for _, a := range selected {
		id := state.NextEntity
		state.NextEntity++
		state.Creatures[id] = Creature{ID: id, Kind: a.kind, Position: a.to, Energy: a.energy, Health: 1}
		state.CreatureIDs = append(state.CreatureIDs, id)
	}
	return nil
}
