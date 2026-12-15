package sim

import "fmt"

// FertilityMax bounds fertility values: every cell's fertility is in
// [0, FertilityMax).
const FertilityMax = 1024

// FertilityRules configure a fixed fertility map that limits where plants can
// grow. The map depends only on the world's seed, size and these rules, so it
// is not part of the state: it is recomputed wherever it is needed and never
// hashed or saved.
type FertilityRules struct {
	// Scale is the spacing, in cells, of the map's lattice, so fertile and
	// barren patches are roughly this wide. Zero disables the map and every
	// cell is fertile. It must be non-negative.
	Scale int32
	// Threshold is the fertility a cell needs for plants: seedlings and
	// sprouts are placed only on cells whose fertility is at least
	// Threshold. It must be in [0, FertilityMax].
	Threshold int32
}

// Enabled reports whether the map restricts plants at all.
func (r FertilityRules) Enabled() bool {
	return r.Scale > 0
}

func (r FertilityRules) validate() error {
	if r.Scale < 0 {
		return fmt.Errorf("fertility scale must be non-negative: %d", r.Scale)
	}
	if r.Threshold < 0 || r.Threshold > FertilityMax {
		return fmt.Errorf("fertility threshold must be between 0 and %d: %d", FertilityMax, r.Threshold)
	}
	return nil
}

// fertilityMap holds the lattice of one world's fertility map. A cell's
// fertility interpolates bilinearly between the four lattice points around
// it, in integer arithmetic.
type fertilityMap struct {
	rules   FertilityRules
	width   int32 // world size in cells
	height  int32
	columns int32 // lattice points per row
	lattice []int64
}

// newFertilityMap draws the lattice for config. Lattice point (i, j), at
// cell (i*Scale, j*Scale), draws one value from its own stream, keyed by the
// seed, tick 0, actor 0, DecisionKindFertility and the ordinal j*columns+i.
// A disabled map has no lattice.
func newFertilityMap(config WorldConfig, rules FertilityRules) (fertilityMap, error) {
	if err := rules.validate(); err != nil {
		return fertilityMap{}, err
	}
	m := fertilityMap{rules: rules, width: config.Width, height: config.Height}
	if !rules.Enabled() {
		return m, nil
	}
	// One lattice point past the last cell in each direction, so every cell
	// has four corners.
	m.columns = (config.Width-1)/rules.Scale + 2
	rows := (config.Height-1)/rules.Scale + 2
	m.lattice = make([]int64, int(m.columns)*int(rows))
	for i := range m.lattice {
		rng := NewDecisionRandom(config.Seed, 0, 0, DecisionKindFertility, uint64(i))
		m.lattice[i] = int64(rng.Uint32() % FertilityMax)
	}
	return m, nil
}

// at returns the fertility of an in-bounds cell. A disabled map returns
// FertilityMax-1 everywhere.
func (m fertilityMap) at(p Position) int32 {
	if !m.rules.Enabled() {
		return FertilityMax - 1
	}
	s := int64(m.rules.Scale)
	i, j := p.X/m.rules.Scale, p.Y/m.rules.Scale
	fx, fy := int64(p.X%m.rules.Scale), int64(p.Y%m.rules.Scale)
	k := int(j)*int(m.columns) + int(i)
	top := m.lattice[k]*(s-fx) + m.lattice[k+1]*fx
	bottom := m.lattice[k+int(m.columns)]*(s-fx) + m.lattice[k+int(m.columns)+1]*fx
	return int32((top*(s-fy) + bottom*fy) / (s * s))
}

// fertile reports whether plants may be placed on an in-bounds cell.
func (m fertilityMap) fertile(p Position) bool {
	return !m.rules.Enabled() || m.at(p) >= m.rules.Threshold
}

// Fertility returns every cell's fertility in row-major order (index
// y*Width+x), for clients that draw the terrain. With the map disabled every
// value is FertilityMax-1.
func Fertility(config WorldConfig, rules FertilityRules) ([]int32, error) {
	if config.Width <= 0 || config.Height <= 0 {
		return nil, fmt.Errorf("world size must be positive: %dx%d", config.Width, config.Height)
	}
	m, err := newFertilityMap(config, rules)
	if err != nil {
		return nil, err
	}
	out := make([]int32, int(config.Width)*int(config.Height))
	for y := range config.Height {
		for x := range config.Width {
			out[int(y)*int(config.Width)+int(x)] = m.at(Position{X: x, Y: y})
		}
	}
	return out, nil
}
