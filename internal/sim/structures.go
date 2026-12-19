package sim

import "fmt"

// structureCells is what stands in each cell: a structure of some kind, or
// water. It answers the questions every phase asks: whether a cell is filled,
// whether it blocks a given creature, and whether one cell can be reached
// from a neighbor.
type structureCells struct {
	kinds map[Position]StructureKind // nil in a world without structures
	water *waterMap                  // nil in a world without water
}

func newStructureCells(config WorldConfig, state *WorldState) structureCells {
	s := structureCells{water: waterFor(config)}
	if len(state.StructureIDs) == 0 {
		return s
	}
	s.kinds = make(map[Position]StructureKind, len(state.StructureIDs))
	for _, id := range state.StructureIDs {
		st := state.Structures[id]
		s.kinds[st.Position] = st.Kind
	}
	return s
}

// filled reports whether p holds water or a structure of any kind. Nothing is
// placed or built in a filled cell.
func (s structureCells) filled(p Position) bool {
	_, ok := s.kinds[p]
	return ok || s.water.at(p)
}

// blocks reports whether p keeps a creature of the given kind out: water and
// every structure do, except a door, which lets people through.
func (s structureCells) blocks(kind EntityKind, p Position) bool {
	st, ok := s.kinds[p]
	return ok && !passes(kind, st) || s.water.at(p)
}

// cornerBlocked reports whether structures and water close the corner between
// a and b for a creature of the given kind.
func (s structureCells) cornerBlocked(kind EntityKind, a, b Position) bool {
	return (len(s.kinds) > 0 || s.water != nil) && cornerBlocked(a, b, func(p Position) bool { return s.blocks(kind, p) })
}

// passes reports whether a creature of the given kind may stand in, step
// through and reach across a structure of kind st: only people, and only
// through doors.
func passes(kind EntityKind, st StructureKind) bool {
	return st == StructureDoor && kind == KindPerson
}

// cornerBlocked is the corner rule: b, diagonally next to a, cannot be
// reached from it when both cells beside the diagonal are filled. Without it,
// walls that touch only at a corner would leak. It is false for cells that
// are not diagonal neighbors. What counts as filled depends on who moves: a
// door is filled for animals and open for people.
//
// Every action that reaches a neighboring cell uses this one function, in the
// phases and in the intent generator.
func cornerBlocked(a, b Position, filled func(Position) bool) bool {
	dx, dy := int64(a.X)-int64(b.X), int64(a.Y)-int64(b.Y)
	if dx*dx != 1 || dy*dy != 1 {
		return false
	}
	return filled(Position{X: a.X, Y: b.Y}) && filled(Position{X: b.X, Y: a.Y})
}

// MaxTreesPerTick bounds the per-tick work spent on growing trees.
const MaxTreesPerTick = 1 << 10

// TreeRules keep trees in the world. The zero value disables them.
type TreeRules struct {
	// Floor enables trees when positive: NewPopulatedWorld starts with this
	// many, and while fewer stand, new ones grow. It must be non-negative.
	Floor int32
	// PerTick is the most trees that try to grow in one tick. It must be
	// between 1 and MaxTreesPerTick when Floor is positive.
	PerTick int32
	// Wood is what each new tree holds. It must be positive when Floor is
	// positive.
	Wood int64
}

func (r TreeRules) validate() error {
	if r.Floor < 0 {
		return fmt.Errorf("tree floor must be non-negative: %d", r.Floor)
	}
	if r.Floor == 0 {
		return nil
	}
	if r.PerTick < 1 || r.PerTick > MaxTreesPerTick {
		return fmt.Errorf("trees per tick must be between 1 and %d: %d", MaxTreesPerTick, r.PerTick)
	}
	if r.Wood <= 0 {
		return fmt.Errorf("tree wood must be positive: %d", r.Wood)
	}
	return nil
}

// treeGround reports whether trees may grow on p: any dry cell in a world
// without a fertility map, and only barren ones in a world with one, so trees
// stay out of the meadows.
func treeGround(fertility fertilityMap, p Position) bool {
	return !fertility.water.at(p) && (!fertility.rules.Enabled() || !fertility.fertile(p))
}

// applyTrees runs last in the environment phase's placements, after
// immigration. While fewer than Floor trees stand, it tries
// min(PerTick, Floor-count) cells. Each attempt draws exactly two values, X
// then Y, from one stream (actor 0, DecisionKindTreeGrowth, ordinal 0), and a
// tree grows there if the ground suits it and nothing holds the cell: no
// structure, living creature or living plant, and no earlier attempt. Trees
// are selected first and created only after their IDs are proven free.
func applyTrees(config WorldConfig, state *WorldState, rules TreeRules, ground FertilityRules) error {
	if err := rules.validate(); err != nil {
		return err
	}
	var standing int64
	for _, id := range state.StructureIDs {
		if state.Structures[id].Kind == StructureTree {
			standing++
		}
	}
	missing := int64(rules.Floor) - standing
	if missing <= 0 {
		return nil
	}
	fertility, err := newFertilityMap(config, ground)
	if err != nil {
		return err
	}

	taken := make(map[Position]struct{})
	for _, id := range state.StructureIDs {
		taken[state.Structures[id].Position] = struct{}{}
	}
	for _, id := range state.CreatureIDs {
		if c := state.Creatures[id]; c.IsAlive() {
			taken[c.Position] = struct{}{}
		}
	}
	for _, id := range state.PlantIDs {
		if p := state.Plants[id]; p.IsAlive() {
			taken[p.Position] = struct{}{}
		}
	}

	var selected []Position
	rng := NewDecisionRandom(config.Seed, state.Tick, 0, DecisionKindTreeGrowth, 0)
	for range min(missing, int64(rules.PerTick)) {
		x := rng.Uint32() % uint32(config.Width)
		y := rng.Uint32() % uint32(config.Height)
		to := Position{X: int32(x), Y: int32(y)}
		if _, held := taken[to]; held || !treeGround(fertility, to) {
			continue
		}
		taken[to] = struct{}{}
		selected = append(selected, to)
	}
	if err := checkIDAllocation(state, len(selected)); err != nil {
		return fmt.Errorf("trees: %w", err)
	}
	if len(selected) > 0 && state.Structures == nil {
		state.Structures = make(map[EntityID]Structure, len(selected))
	}
	for _, to := range selected {
		id := state.NextEntity
		state.NextEntity++
		state.Structures[id] = Structure{ID: id, Kind: StructureTree, Position: to, Wood: rules.Wood}
		state.StructureIDs = append(state.StructureIDs, id)
	}
	return nil
}
