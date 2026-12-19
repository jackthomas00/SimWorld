package sim

import (
	"fmt"
	"slices"
)

// Rect is the cells [MinX, MaxX) x [MinY, MaxY).
type Rect struct {
	MinX int32 `json:"min_x"`
	MinY int32 `json:"min_y"`
	MaxX int32 `json:"max_x"`
	MaxY int32 `json:"max_y"`
}

func (r Rect) Width() int32  { return r.MaxX - r.MinX }
func (r Rect) Height() int32 { return r.MaxY - r.MinY }

func (r Rect) Contains(p Position) bool {
	return p.X >= r.MinX && p.X < r.MaxX && p.Y >= r.MinY && p.Y < r.MaxY
}

// ContainsRect reports whether every cell of o is in r.
func (r Rect) ContainsRect(o Rect) bool {
	return o.MinX >= r.MinX && o.MaxX <= r.MaxX && o.MinY >= r.MinY && o.MaxY <= r.MaxY
}

// empty reports whether r has no cells.
func (r Rect) empty() bool {
	return r.MinX >= r.MaxX || r.MinY >= r.MaxY
}

// grow returns r extended by n cells on every side and clipped to bounds.
func (r Rect) grow(n int32, bounds Rect) Rect {
	clip := func(v, lo, hi int64) int32 { return int32(min(max(v, lo), hi)) }
	return Rect{
		MinX: clip(int64(r.MinX)-int64(n), int64(bounds.MinX), int64(bounds.MaxX)),
		MinY: clip(int64(r.MinY)-int64(n), int64(bounds.MinY), int64(bounds.MaxY)),
		MaxX: clip(int64(r.MaxX)+int64(n), int64(bounds.MinX), int64(bounds.MaxX)),
		MaxY: clip(int64(r.MaxY)+int64(n), int64(bounds.MinY), int64(bounds.MaxY)),
	}
}

func worldRect(config WorldConfig) Rect {
	return Rect{MaxX: config.Width, MaxY: config.Height}
}

// Region is one cell of a partition of the world. A creature belongs to the
// region that holds its position in S_t, and only that region generates its
// intents.
type Region struct {
	ID     RegionID `json:"id"`
	Bounds Rect     `json:"bounds"`
}

// GridRegions partitions a width x height world into regionWidth x
// regionHeight rectangles in row-major order, numbered from 0. Regions on the
// right and bottom edges are cut short when the sizes do not divide the
// world, and a region larger than the world is cut to it.
func GridRegions(width, height, regionWidth, regionHeight int32) ([]Region, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("world size must be positive: %dx%d", width, height)
	}
	if regionWidth <= 0 || regionHeight <= 0 {
		return nil, fmt.Errorf("region size must be positive: %dx%d", regionWidth, regionHeight)
	}
	var regions []Region
	for y := int64(0); y < int64(height); y += int64(regionHeight) {
		for x := int64(0); x < int64(width); x += int64(regionWidth) {
			r := Rect{
				MinX: int32(x), MinY: int32(y),
				MaxX: int32(min(x+int64(regionWidth), int64(width))),
				MaxY: int32(min(y+int64(regionHeight), int64(height))),
			}
			regions = append(regions, Region{ID: RegionID(len(regions)), Bounds: r})
		}
	}
	return regions, nil
}

// HaloWidth is how far beyond its region a worker must see for its intents to
// match the sequential generator's. A creature reads the cells within
// SenseRadius of itself (food, prey, predators and people, whose
// PersonFleeRadius is no larger) and its eight neighbors
// (free cells), and SenseRadius is at least 1, so it reads nothing farther.
// With HerbivoreSpacing on, a herbivore also reads its neighbors' neighbors,
// two cells away, and with HerbivoreAlarmRadius on, the predators within
// FleeRadius of any herbivore that close.
//
// With Night on, predators read PredatorSense cells at night. Sight in the day
// reads only cells between a predator and its prey.
//
// With HerbivoreEscapeSteps on, a cornered herbivore reads the cells within that
// many steps, and with Stroll on, a strolling predator reads the herbivores
// within Stroll.Follow and everyone within FleeRadius + 1.
//
// The corner rule adds nothing: it reads the two cells beside a diagonal step,
// which are no farther from the creature than the step's two ends.
//
// Water adds nothing either. It comes from the config, not the window, and the
// cells between a creature and food it senses are no farther than the food.
func HaloWidth(rules BehaviorRules) int32 {
	halo := max(rules.SenseRadius, rules.Night.PredatorSense, rules.HerbivoreEscapeSteps, rules.Stroll.Follow)
	if rules.Stroll.On() {
		halo = max(halo, rules.FleeRadius+1)
	}
	if rules.HerbivoreSpacing > 0 {
		halo = max(halo, 2)
	}
	if rules.HerbivoreAlarmRadius > 0 {
		halo = max(halo, rules.HerbivoreAlarmRadius+rules.FleeRadius)
	}
	return halo
}

// RegionInput is everything needed to generate one region's intents for one
// tick. It is plain data: it shares nothing with the world it was cut from.
type RegionInput struct {
	Tick   Tick   `json:"tick"`
	Region Region `json:"region"`
	// Window is the region grown by the halo and clipped to the world: the
	// cells whose entities are included.
	Window Rect `json:"window"`
	// Creatures and Plants are the living entities inside Window, and
	// Structures its trees and walls, in S_t's ID-slice order.
	Creatures  []Creature  `json:"creatures"`
	Plants     []Plant     `json:"plants"`
	Structures []Structure `json:"structures"`
}

// NewRegionInput cuts region and a halo of halo cells around it out of the
// snapshot S_t. Use HaloWidth for the halo; a narrower one changes intents.
func NewRegionInput(config WorldConfig, snapshot WorldState, region Region, halo int32) (RegionInput, error) {
	inputs, err := NewRegionInputs(config, snapshot, []Region{region}, halo)
	if err != nil {
		return RegionInput{}, err
	}
	return inputs[0], nil
}

// NewRegionInputs is NewRegionInput for many regions of one snapshot. It
// buckets the living entities by cell once, so each region costs the cells of
// its window and the entities in it, not a pass over the whole snapshot.
func NewRegionInputs(config WorldConfig, snapshot WorldState, regions []Region, halo int32) ([]RegionInput, error) {
	world := worldRect(config)
	if halo < 0 {
		return nil, fmt.Errorf("halo must be non-negative: %d", halo)
	}
	for _, r := range regions {
		if r.Bounds.empty() || !world.ContainsRect(r.Bounds) {
			return nil, fmt.Errorf("region %d %+v is not a non-empty part of the %dx%d world",
				r.ID, r.Bounds, config.Width, config.Height)
		}
	}

	creatures := make([]Creature, 0, len(snapshot.CreatureIDs))
	for _, id := range snapshot.CreatureIDs {
		if c, ok := snapshot.Creatures[id]; ok && c.IsAlive() && world.Contains(c.Position) {
			creatures = append(creatures, c)
		}
	}
	plants := make([]Plant, 0, len(snapshot.PlantIDs))
	for _, id := range snapshot.PlantIDs {
		if p, ok := snapshot.Plants[id]; ok && p.IsAlive() && world.Contains(p.Position) {
			plants = append(plants, p)
		}
	}
	structures := make([]Structure, 0, len(snapshot.StructureIDs))
	for _, id := range snapshot.StructureIDs {
		if st, ok := snapshot.Structures[id]; ok && world.Contains(st.Position) {
			structures = append(structures, st)
		}
	}
	creaturesAt := bucketByCell(config, creatures, func(c Creature) Position { return c.Position })
	plantsAt := bucketByCell(config, plants, func(p Plant) Position { return p.Position })

	structuresAt := bucketByCell(config, structures, func(st Structure) Position { return st.Position })

	inputs := make([]RegionInput, len(regions))
	for i, r := range regions {
		window := r.Bounds.grow(halo, world)
		inputs[i] = RegionInput{
			Tick:       snapshot.Tick,
			Region:     r,
			Window:     window,
			Creatures:  gather(creaturesAt, window, creatures),
			Plants:     gather(plantsAt, window, plants),
			Structures: gather(structuresAt, window, structures),
		}
	}
	return inputs, nil
}

// cellBuckets lists, for each cell of the world in row-major order, the
// indexes into an entity slice of the entities in that cell, ascending:
// index[start[i]:start[i+1]].
type cellBuckets struct {
	width int
	start []int
	index []int
}

func bucketByCell[E any](config WorldConfig, entities []E, pos func(E) Position) cellBuckets {
	width, cells := int(config.Width), int(config.Width)*int(config.Height)
	cell := func(p Position) int { return int(p.Y)*width + int(p.X) }
	b := cellBuckets{width: width, start: make([]int, cells+1), index: make([]int, len(entities))}
	for _, e := range entities {
		b.start[cell(pos(e))+1]++
	}
	for i := range cells {
		b.start[i+1] += b.start[i]
	}
	next := slices.Clone(b.start[:cells])
	for i, e := range entities {
		c := cell(pos(e))
		b.index[next[c]] = i
		next[c]++
	}
	return b
}

// gather returns the entities in window, in the order of entities.
func gather[E any](b cellBuckets, window Rect, entities []E) []E {
	var picked []int
	for y := int(window.MinY); y < int(window.MaxY); y++ {
		row := y * b.width
		picked = append(picked, b.index[b.start[row+int(window.MinX)]:b.start[row+int(window.MaxX)]]...)
	}
	slices.Sort(picked)
	var out []E
	if len(picked) > 0 {
		out = make([]E, len(picked))
		for i, j := range picked {
			out[i] = entities[j]
		}
	}
	return out
}

// GenerateRegion returns the intents of the creatures inside in.Region, in
// ascending actor ID order. Its intents for those creatures are exactly the
// sequential generator's, so merging every region's output with mergeIntents
// reproduces the sequential intents, provided the regions partition the world
// and every input was cut from the same snapshot.
//
// The input is checked before use, so a malformed one from another process is
// an error, not a panic or a silently different result. Its window must
// include a halo of HaloWidth(rules) cells around the region, clipped to the
// world.
func GenerateRegion(config WorldConfig, rules BehaviorRules, in RegionInput) (Intents, error) {
	if err := rules.Validate(); err != nil {
		return Intents{}, err
	}
	if need := in.Region.Bounds.grow(HaloWidth(rules), worldRect(config)); !in.Window.ContainsRect(need) {
		return Intents{}, fmt.Errorf("region %d: window %+v does not cover the halo %+v", in.Region.ID, in.Window, need)
	}
	return generateRegion(config, rules, in)
}

// generateRegion is GenerateRegion without the rules and halo checks, so
// tests can run it with a halo that is too narrow.
func generateRegion(config WorldConfig, rules BehaviorRules, in RegionInput) (Intents, error) {
	r := in.Region
	if r.Bounds.empty() || !in.Window.ContainsRect(r.Bounds) || !worldRect(config).ContainsRect(in.Window) {
		return Intents{}, fmt.Errorf("region %d: bounds %+v must be non-empty and inside window %+v, inside the %dx%d world",
			r.ID, r.Bounds, in.Window, config.Width, config.Height)
	}
	if err := config.validateWater(); err != nil {
		return Intents{}, fmt.Errorf("region %d: %w", r.ID, err)
	}

	// Build the window's snapshot, checking each entity on the way in.
	snapshot := WorldState{
		Tick:        in.Tick,
		CreatureIDs: make([]EntityID, 0, len(in.Creatures)),
		Creatures:   make(map[EntityID]Creature, len(in.Creatures)),
		PlantIDs:    make([]EntityID, 0, len(in.Plants)),
		Plants:      make(map[EntityID]Plant, len(in.Plants)),

		StructureIDs: make([]EntityID, 0, len(in.Structures)),
		Structures:   make(map[EntityID]Structure, len(in.Structures)),
	}
	used := func(id EntityID) bool {
		_, c := snapshot.Creatures[id]
		_, p := snapshot.Plants[id]
		_, s := snapshot.Structures[id]
		return id == 0 || c || p || s
	}
	var own []EntityID
	for _, c := range in.Creatures {
		if used(c.ID) || !c.IsAlive() || !in.Window.Contains(c.Position) {
			return Intents{}, fmt.Errorf("region %d: creature %d must have a fresh non-zero ID, be alive and be inside the window",
				r.ID, c.ID)
		}
		snapshot.CreatureIDs = append(snapshot.CreatureIDs, c.ID)
		snapshot.Creatures[c.ID] = c
		if r.Bounds.Contains(c.Position) {
			own = append(own, c.ID)
		}
	}
	for _, p := range in.Plants {
		if used(p.ID) || !p.IsAlive() || !in.Window.Contains(p.Position) {
			return Intents{}, fmt.Errorf("region %d: plant %d must have a fresh non-zero ID, be alive and be inside the window",
				r.ID, p.ID)
		}
		snapshot.PlantIDs = append(snapshot.PlantIDs, p.ID)
		snapshot.Plants[p.ID] = p
	}
	for _, st := range in.Structures {
		if used(st.ID) || !st.stocked() || !in.Window.Contains(st.Position) {
			return Intents{}, fmt.Errorf("region %d: structure %d must have a fresh non-zero ID, hold its material and be inside the window",
				r.ID, st.ID)
		}
		snapshot.StructureIDs = append(snapshot.StructureIDs, st.ID)
		snapshot.Structures[st.ID] = st
	}

	if err := validateDry(config, snapshot); err != nil {
		return Intents{}, fmt.Errorf("region %d: %w", r.ID, err)
	}

	b := newWindowBehavior(config, snapshot, rules, in.Window)
	// The index keeps one creature per cell, so a creature that is not the
	// one indexed at its cell shares that cell with another.
	for _, c := range in.Creatures {
		if b.creatureAt[b.cell(c.Position)] != c.ID {
			return Intents{}, fmt.Errorf("region %d: creature %d shares cell %+v with creature %d",
				r.ID, c.ID, c.Position, b.creatureAt[b.cell(c.Position)])
		}
	}

	for _, st := range in.Structures {
		if id := b.creatureAt[b.cell(st.Position)]; id != 0 && !passes(b.creatureKind[b.cell(st.Position)], st.Kind) {
			return Intents{}, fmt.Errorf("region %d: creature %d is inside structure %d at %+v", r.ID, id, st.ID, st.Position)
		}
	}

	slices.Sort(own)
	var out Intents
	b.generateFor(own, &out)
	return out, nil
}
