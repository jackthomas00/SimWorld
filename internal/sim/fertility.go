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

// valueNoise is a smooth map of values in [0, FertilityMax): one draw per
// point of a lattice, and bilinear interpolation between the four points
// around a cell, in integer arithmetic.
type valueNoise struct {
	scale   int32 // cells between lattice points
	columns int32 // lattice points per row
	lattice []int64
}

// newValueNoise draws the lattice for config. Lattice point (i, j), at cell
// (i*scale, j*scale), draws one value from its own stream, keyed by the seed,
// tick 0, actor 0, kind and the ordinal (j*columns+i)*spacing.
//
// A stream depends only on the sum of what keys it (see NewDecisionRandom), so
// with a spacing of 1 the maps of neighboring seeds, or of neighboring kinds,
// are the same map moved over by one lattice point. A wide spacing keeps the
// sums, and so the maps, apart.
func newValueNoise(config WorldConfig, scale int32, kind DecisionKind, spacing uint64) valueNoise {
	// One lattice point past the last cell in each direction, so every cell
	// has four corners.
	n := valueNoise{scale: scale, columns: (config.Width-1)/scale + 2}
	rows := (config.Height-1)/scale + 2
	n.lattice = make([]int64, int(n.columns)*int(rows))
	for i := range n.lattice {
		rng := NewDecisionRandom(config.Seed, 0, 0, kind, uint64(i)*spacing)
		n.lattice[i] = int64(rng.Uint32() % FertilityMax)
	}
	return n
}

func (n valueNoise) at(p Position) int32 {
	s := int64(n.scale)
	i, j := p.X/n.scale, p.Y/n.scale
	fx, fy := int64(p.X%n.scale), int64(p.Y%n.scale)
	k := int(j)*int(n.columns) + int(i)
	top := n.lattice[k]*(s-fx) + n.lattice[k+1]*fx
	bottom := n.lattice[k+int(n.columns)]*(s-fx) + n.lattice[k+int(n.columns)+1]*fx
	return int32((top*(s-fy) + bottom*fy) / (s * s))
}

// fertilityMap is one world's fertility, from its own noise
// (DecisionKindFertility), and its water, where nothing grows.
type fertilityMap struct {
	rules FertilityRules
	noise valueNoise
	water *waterMap
}

// newFertilityMap draws the map for config. A disabled one has no noise.
func newFertilityMap(config WorldConfig, rules FertilityRules) (fertilityMap, error) {
	if err := rules.validate(); err != nil {
		return fertilityMap{}, err
	}
	m := fertilityMap{rules: rules, water: waterFor(config)}
	if rules.Enabled() {
		m.noise = newValueNoise(config, rules.Scale, DecisionKindFertility, 1)
	}
	return m, nil
}

// at returns the fertility of an in-bounds cell, whether or not it is under
// water. A disabled map returns FertilityMax-1 everywhere.
func (m fertilityMap) at(p Position) int32 {
	if !m.rules.Enabled() {
		return FertilityMax - 1
	}
	return m.noise.at(p)
}

// fertile reports whether plants may be placed on an in-bounds cell.
func (m fertilityMap) fertile(p Position) bool {
	return !m.water.at(p) && (!m.rules.Enabled() || m.at(p) >= m.rules.Threshold)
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
