package sim

import "fmt"

// RockRules configure rocky ground: patches of dry land where no plant spreads
// or sprouts and no tree grows, and the only ground outcrops stand on. People
// can still plant there. Like fertility, it follows from the seed, so it is
// not state.
type RockRules struct {
	// Scale is the spacing, in cells, of the noise that rock is drawn from, so
	// patches are roughly this wide. Zero disables rock. It must be
	// non-negative.
	Scale int32
	// Share is how much of the dry land is rocky, out of 1000: the cells where
	// the noise is highest. It is a share rather than a level so that every
	// world has rock. Cells with equal noise are all rocky or none, so there is
	// slightly more than this. It must be in [0, 1000].
	Share int32
}

// Enabled reports whether the world has rocky ground.
func (r RockRules) Enabled() bool { return r.Scale > 0 && r.Share > 0 }

func (r RockRules) validate() error {
	if r.Scale < 0 {
		return fmt.Errorf("rock scale must be non-negative: %d", r.Scale)
	}
	if r.Share < 0 || r.Share > 1000 {
		return fmt.Errorf("the share of rock must be between 0 and 1000: %d", r.Share)
	}
	return nil
}

// rockMap is one world's rocky ground. It is read-only once built, and nil for
// a world without any.
type rockMap struct {
	noise valueNoise // DecisionKindRock
	level int32      // dry cells at least this high are rocky
	water *waterMap
}

// at reports whether an in-bounds cell is rocky.
func (m *rockMap) at(p Position) bool {
	return m != nil && !m.water.at(p) && m.noise.at(p) >= m.level
}

// rockKey is everything a rock map depends on.
type rockKey struct {
	width, height int32
	seed          uint64
	water         WaterRules
	rules         RockRules
}

// rockMaps remembers the maps of the last worlds used: several phases of every
// tick need one, and finding the level visits the whole world.
var rockMaps mapCache[rockKey, *rockMap]

// rockFor returns the world's rock map, or nil if it has none. The rules must
// be valid.
func rockFor(config WorldConfig, rules RockRules) *rockMap {
	if !rules.Enabled() {
		return nil
	}
	key := rockKey{config.Width, config.Height, config.Seed, config.Water, rules}
	return rockMaps.get(key, func() *rockMap { return newRockMap(config, rules) })
}

// newRockMap draws the noise and takes the highest level that leaves at least
// Share of the dry land at or above it.
func newRockMap(config WorldConfig, rules RockRules) *rockMap {
	m := &rockMap{noise: newValueNoise(config, rules.Scale, DecisionKindRock), water: waterFor(config)}
	var at [FertilityMax]int64 // dry cells at each level
	var dry int64
	for y := range config.Height {
		for x := range config.Width {
			if p := (Position{X: x, Y: y}); !m.water.at(p) {
				at[m.noise.at(p)]++
				dry++
			}
		}
	}
	want := (dry*int64(rules.Share) + 999) / 1000
	m.level = FertilityMax
	for rocky := int64(0); rocky < want; rocky += at[m.level] {
		m.level--
	}
	return m
}

// Rock returns whether each cell is rocky, in row-major order (index
// y*Width+x), for clients that draw the terrain. It is nil for a world without
// rock.
func Rock(config WorldConfig, rules RockRules) ([]bool, error) {
	if err := rules.validate(); err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 {
		return nil, fmt.Errorf("world size must be positive: %dx%d", config.Width, config.Height)
	}
	if err := config.validateWater(); err != nil {
		return nil, err
	}
	m := rockFor(config, rules)
	if m == nil {
		return nil, nil
	}
	out := make([]bool, int(config.Width)*int(config.Height))
	for i := range out {
		out[i] = m.at(Position{X: int32(i % int(config.Width)), Y: int32(i / int(config.Width))})
	}
	return out, nil
}
