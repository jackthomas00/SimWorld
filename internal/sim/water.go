package sim

import (
	"cmp"
	"fmt"
	"slices"
	"sync"
)

// WaterRules configure lakes and rivers. They depend only on the world's
// seed, size and these rules, so like fertility they are not state: they are
// never hashed or saved. The rules are part of WorldConfig rather than Rules
// because everything that checks a state or generates intents needs them, and
// all of it, remote workers included, already has the config.
//
// Water keeps out every creature, plant and structure, and counts as filled
// for the corner rule. It does not hide what is behind it.
type WaterRules struct {
	// Scale is the spacing, in cells, of the two noise maps that water is
	// drawn from, so lakes and the bends of rivers are roughly this wide.
	// Zero disables water. It must be non-negative.
	Scale int32 `json:"scale"`
	// Lakes is the level below which the first map is a lake. Rivers is how
	// near to the middle of its range the second has to be for a river, and
	// Reach the level of the first at which rivers run dry, so the higher it
	// is, the farther from lakes they go. All are out of FertilityMax, and zero
	// means none.
	Lakes  int32 `json:"lakes"`
	Rivers int32 `json:"rivers"`
	Reach  int32 `json:"reach"`
}

// Enabled reports whether the world may have water.
func (r WaterRules) Enabled() bool { return r.Scale > 0 }

// maxWaterCells bounds the map, which is kept in memory for the whole world.
const maxWaterCells = 1 << 26

// minLand is the number of cells below which a piece of land that water cuts
// off is flooded instead of connected.
const minLand = 24

func (c WorldConfig) validateWater() error {
	r := c.Water
	if r.Scale < 0 {
		return fmt.Errorf("water scale must be non-negative: %d", r.Scale)
	}
	for _, v := range []int32{r.Lakes, r.Rivers, r.Reach} {
		if v < 0 || v > FertilityMax {
			return fmt.Errorf("lakes, rivers and their reach must be between 0 and %d: %d, %d and %d", FertilityMax, r.Lakes, r.Rivers, r.Reach)
		}
	}
	if r.Enabled() && (c.Width <= 0 || c.Height <= 0 || int64(c.Width)*int64(c.Height) > maxWaterCells) {
		return fmt.Errorf("a world with water must have between 1 and %d cells: %dx%d", maxWaterCells, c.Width, c.Height)
	}
	return nil
}

// waterMap marks the cells under water. It is read-only once built, and nil
// for a world without water.
type waterMap struct {
	width, height int32
	wet           []bool // row-major
}

// at reports whether p is under water. Cells outside the world are not.
func (m *waterMap) at(p Position) bool {
	return m != nil && p.InBounds(m.width, m.height) && m.wet[int(p.Y)*int(m.width)+int(p.X)]
}

// waterKey is everything a water map depends on.
type waterKey struct {
	width, height int32
	seed          uint64
	rules         WaterRules
}

// waterMaps remembers the maps of the last maxWaterMaps worlds used. Every
// phase of every tick needs one, and building it visits the whole world. A
// map is a pure function of its key, so remembering it cannot change a result.
var waterMaps struct {
	sync.Mutex
	byKey map[waterKey]*waterMap
	order []waterKey // oldest first
}

const maxWaterMaps = 64

// waterFor returns config's water map, or nil if it has none or its rules are
// invalid, which validateState and World.step report.
func waterFor(config WorldConfig) *waterMap {
	if !config.Water.Enabled() || config.validateWater() != nil {
		return nil
	}
	key := waterKey{config.Width, config.Height, config.Seed, config.Water}
	waterMaps.Lock()
	defer waterMaps.Unlock()
	if m, ok := waterMaps.byKey[key]; ok {
		return m
	}
	m := newWaterMap(config)
	if waterMaps.byKey == nil {
		waterMaps.byKey = map[waterKey]*waterMap{}
	}
	if len(waterMaps.order) == maxWaterMaps {
		delete(waterMaps.byKey, waterMaps.order[0])
		waterMaps.order = slices.Delete(waterMaps.order, 0, 1)
	}
	waterMaps.byKey[key] = m
	waterMaps.order = append(waterMaps.order, key)
	return m
}

// newWaterMap draws the lakes and rivers and then makes sure that all land
// can be reached from all other land.
func newWaterMap(config WorldConfig) *waterMap {
	r := config.Water
	const spacing = 1 << 32
	lakes := newValueNoise(config, r.Scale, DecisionKindLakes, spacing)
	rivers := newValueNoise(config, r.Scale, DecisionKindRivers, spacing)
	m := &waterMap{width: config.Width, height: config.Height, wet: make([]bool, int(config.Width)*int(config.Height))}
	for i := range m.wet {
		p := Position{X: int32(i % int(m.width)), Y: int32(i / int(m.width))}
		level, off := lakes.at(p), rivers.at(p)-FertilityMax/2
		m.wet[i] = level < r.Lakes || level < r.Reach && max(off, -off) < r.Rivers
	}
	m.connect()
	return m
}

// sides calls visit with the cells beside cell i: up, left, right, down.
func (m *waterMap) sides(i int, visit func(int)) {
	w := int(m.width)
	if i >= w {
		visit(i - w)
	}
	if i%w > 0 {
		visit(i - 1)
	}
	if i%w < w-1 {
		visit(i + 1)
	}
	if i+w < len(m.wet) {
		visit(i + w)
	}
}

// connect floods pieces of land smaller than minLand, except the largest
// piece, and joins the others with fords: lines of cells turned back into
// land. Cells joined only at a corner are separate pieces, since the corner
// rule stops anyone from stepping between them.
//
// Fords are as short as they can be. A search from all land at once finds, for
// each water cell, the nearest piece; where the areas of two pieces meet is a
// crossing between them. Crossings are taken shortest first, then in row-major
// order, skipping those between pieces already joined.
func (m *waterMap) connect() {
	// owner is the piece a cell belongs to, from 1, and 0 for water.
	owner := make([]int, len(m.wet))
	pieces := [][]int{nil}
	for i := range m.wet {
		if m.wet[i] || owner[i] != 0 {
			continue
		}
		id := len(pieces)
		owner[i] = id
		piece := []int{i}
		for k := 0; k < len(piece); k++ {
			m.sides(piece[k], func(j int) {
				if !m.wet[j] && owner[j] == 0 {
					owner[j] = id
					piece = append(piece, j)
				}
			})
		}
		pieces = append(pieces, piece)
	}
	largest := 0
	for id, piece := range pieces {
		if len(piece) > len(pieces[largest]) {
			largest = id
		}
	}
	for id, piece := range pieces {
		if id != largest && len(piece) < minLand {
			for _, i := range piece {
				m.wet[i], owner[i] = true, 0
			}
		}
	}

	// from is the cell each water cell was reached from, and far its distance
	// from land.
	from, far := make([]int, len(m.wet)), make([]int, len(m.wet))
	var queue []int
	for i := range m.wet {
		if !m.wet[i] {
			queue = append(queue, i)
		}
	}
	for k := 0; k < len(queue); k++ {
		i := queue[k]
		m.sides(i, func(j int) {
			if owner[j] == 0 {
				owner[j], from[j], far[j] = owner[i], i, far[i]+1
				queue = append(queue, j)
			}
		})
	}

	type crossing struct{ length, a, b int }
	var crossings []crossing
	for i := range m.wet {
		m.sides(i, func(j int) {
			if i < j && owner[i] != owner[j] {
				crossings = append(crossings, crossing{far[i] + far[j], i, j})
			}
		})
	}
	slices.SortFunc(crossings, func(x, y crossing) int {
		return cmp.Or(cmp.Compare(x.length, y.length), cmp.Compare(x.a, y.a), cmp.Compare(x.b, y.b))
	})
	joined := make([]int, len(pieces)) // union-find parents
	for id := range joined {
		joined[id] = id
	}
	root := func(id int) int {
		for joined[id] != id {
			joined[id] = joined[joined[id]]
			id = joined[id]
		}
		return id
	}
	for _, c := range crossings {
		a, b := root(owner[c.a]), root(owner[c.b])
		if a == b {
			continue
		}
		joined[a] = b
		for _, i := range [...]int{c.a, c.b} {
			for ; m.wet[i]; i = from[i] {
				m.wet[i] = false
			}
		}
	}
}

// Water reports for every cell whether it is under water, in row-major order
// (index y*Width+x), for clients that draw it. It returns nil for a world
// without water.
func Water(config WorldConfig) ([]bool, error) {
	if err := config.validateWater(); err != nil {
		return nil, err
	}
	m := waterFor(config)
	if m == nil {
		return nil, nil
	}
	return slices.Clone(m.wet), nil
}

// WaterAt returns a function that reports whether a cell is under water. It is
// safe for concurrent use. Where the config has no water, or an invalid one,
// nothing is.
func WaterAt(config WorldConfig) func(Position) bool {
	return waterFor(config).at
}
