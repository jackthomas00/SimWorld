package game

import (
	"fmt"
	"math"

	"github.com/jackthomas00/simworld/internal/sim"
)

// The beginner village: a few houses with beds and a walled plot, built once
// when the world is made. Players without a bed of their own start there.
//
// It is ordinary structures and plants, so the engine knows nothing of it. What
// makes it a village is the zone: the server drops inputs that would take a
// village structure apart or build in its way before they reach the engine, for
// players and bots alike. Where it is follows from the world's seed and rules,
// so a server that loads a checkpoint finds it again without storing anything.

// villagePlan is the village seen from above: W wall, D door, B bed, H hearth, S store, p a plant,
// ',' floor of the plot, '.' floor of a house, ' ' open street.
var villagePlan = []string{
	"WWWWWWWWWWWWW",
	"WB.BWB.BWB.BW",
	"W...W...W...W",
	"WWDWWWDWWWDWW",
	"             ",
	"WWWWWWDWWWWWW",
	"Wppppp,pppppW",
	"Wppppp,pppppW",
	"W,,S,,,,,H,,W",
	"Wppppp,pppppW",
	"Wppppp,pppppW",
	"WWWWWWDWWWWWW",
	"             ",
	"WWDWWWDWWWDWW",
	"W...W...W...W",
	"WB.BWB.BWB.BW",
	"WWWWWWWWWWWWW",
}

// zoneJSON is the rectangle of cells a village takes up.
type zoneJSON struct {
	X      int32 `json:"x"`
	Y      int32 `json:"y"`
	Width  int32 `json:"width"`
	Height int32 `json:"height"`
}

func (z zoneJSON) contains(p sim.Position) bool {
	return p.X >= z.X && p.X < z.X+z.Width && p.Y >= z.Y && p.Y < z.Y+z.Height
}

// village is where a world's village stands.
type village struct {
	zone  zoneJSON
	built map[sim.Position]sim.StructureKind
	// beds, floors and plot are where people can appear: in bed, or else
	// elsewhere indoors, or else in the plot.
	beds, floors, plot []sim.Position
	plants             []sim.Position
	store              sim.Position
}

func villageIn(zone zoneJSON) *village {
	v := &village{zone: zone, built: map[sim.Position]sim.StructureKind{}}
	for y, row := range villagePlan {
		for x, c := range row {
			p := sim.Position{X: zone.X + int32(x), Y: zone.Y + int32(y)}
			switch c {
			case 'W':
				v.built[p] = sim.StructureWall
			case 'D':
				v.built[p] = sim.StructureDoor
			case 'B':
				v.built[p] = sim.StructureBed
				v.beds = append(v.beds, p)
			case 'H':
				v.built[p] = sim.StructureHearth
			case 'S':
				v.built[p], v.store = sim.StructureStore, p
			case 'p':
				v.plants = append(v.plants, p)
				v.plot = append(v.plot, p)
			case ',':
				v.plot = append(v.plot, p)
			case '.':
				v.floors = append(v.floors, p)
			}
		}
	}
	return v
}

// findVillage picks where a world's village goes, from its water, rock and
// fertility alone. The ground must be dry and free of rock, with a dry cell all
// around so that the village never blocks the way along a bank. Of such places
// it takes the one with the most meadow, close to water. It returns nil when
// there is no such place, as in a very small world.
func findVillage(config sim.WorldConfig, ground sim.FertilityRules) (*village, error) {
	wet, err := sim.Water(config)
	if err != nil {
		return nil, err
	}
	rocky, err := sim.Rock(config, ground.Rock)
	if err != nil {
		return nil, err
	}
	fertility, err := sim.Fertility(config, ground)
	if err != nil {
		return nil, err
	}
	w, h := config.Width, config.Height
	width, height := int32(len(villagePlan[0])), int32(len(villagePlan))

	// Sums over the rectangle from the corner of the map, so that each place is
	// judged at once.
	sums := func(has func(i int) bool) func(x0, y0, x1, y1 int32) int32 {
		sum := make([]int32, (w+1)*(h+1))
		for y := range h {
			for x := range w {
				n := sum[y*(w+1)+x+1] + sum[(y+1)*(w+1)+x] - sum[y*(w+1)+x]
				if has(int(y*w + x)) {
					n++
				}
				sum[(y+1)*(w+1)+x+1] = n
			}
		}
		return func(x0, y0, x1, y1 int32) int32 { // without x1 and y1
			x0, y0, x1, y1 = max(x0, 0), max(y0, 0), min(x1, w), min(y1, h)
			return sum[y1*(w+1)+x1] - sum[y0*(w+1)+x1] - sum[y1*(w+1)+x0] + sum[y0*(w+1)+x0]
		}
	}
	water := sums(func(i int) bool { return wet != nil && wet[i] })
	rock := sums(func(i int) bool { return rocky != nil && rocky[i] })
	meadow := sums(func(i int) bool { return fertility == nil || fertility[i] >= ground.Threshold })

	best, at := int32(math.MinInt32), zoneJSON{Width: width, Height: height}
	for y := int32(1); y+height < h; y++ {
		for x := int32(1); x+width < w; x++ {
			if water(x-1, y-1, x+width+1, y+height+1) > 0 || rock(x, y, x+width, y+height) > 0 {
				continue
			}
			score := 2 * meadow(x, y, x+width, y+height)
			// A place without water within nearWater steps loses to one with a
			// tenth less meadow.
			const nearWater = 6
			if water(x-nearWater, y-nearWater, x+width+nearWater, y+height+nearWater) == 0 {
				score -= 2 * width * height / 10
			}
			if score > best { // the first one wins a draw
				best, at.X, at.Y = score, x, y
			}
		}
	}
	if best == math.MinInt32 {
		return nil, nil
	}
	return villageIn(at), nil
}

// buildVillage puts the village into a new world. Whatever was placed on its
// ground makes way. Without a place for one the world stays as it is.
func buildVillage(w *sim.World, s WorldSettings) (*sim.World, error) {
	v, err := findVillage(w.Config(), s.Fertility)
	if v == nil || err != nil {
		return w, err
	}
	cp, err := w.Checkpoint()
	if err != nil {
		return nil, err
	}
	state := &cp.State
	state.CreatureIDs = clearZone(v.zone, state.CreatureIDs, state.Creatures, func(c sim.Creature) sim.Position { return c.Position })
	state.PlantIDs = clearZone(v.zone, state.PlantIDs, state.Plants, func(p sim.Plant) sim.Position { return p.Position })
	state.StructureIDs = clearZone(v.zone, state.StructureIDs, state.Structures, func(st sim.Structure) sim.Position { return st.Position })
	if w, err = sim.Restore(cp); err != nil {
		return nil, fmt.Errorf("village: %w", err)
	}
	// In the order of the plan, so that a seed always gives the same IDs.
	for y := v.zone.Y; y < v.zone.Y+v.zone.Height; y++ {
		for x := v.zone.X; x < v.zone.X+v.zone.Width; x++ {
			p := sim.Position{X: x, Y: y}
			st := sim.Structure{Kind: v.built[p], Position: p}
			switch st.Kind {
			case 0:
				continue
			case sim.StructureWall:
				st.Wood = s.Work.WallWood
			case sim.StructureDoor:
				st.Wood = s.Work.DoorWood
			case sim.StructureBed:
				st.Wood, st.Stone = s.Work.BedWood, s.Work.BedStone
			case sim.StructureHearth:
				st.Wood, st.Stone = s.Work.HearthWood, s.Work.HearthStone
			case sim.StructureStore:
				st.Food = s.StoreFood
			}
			w.AddStructure(st)
		}
	}
	for i, p := range v.plants {
		w.AddPlant(sim.Plant{Position: p, Energy: villagePlantEnergy(i), Health: 1})
	}
	return w, nil
}

// villagePlantEnergy is what the i-th plant in the plot holds at the start. They
// are of every age, from a sprout to ripe, so that there is work every day.
func villagePlantEnergy(i int) int64 { return int64(2+i*7%20) * EnergyScale }

// clearZone deletes what is in the zone and returns the IDs left, in order.
func clearZone[T any](zone zoneJSON, ids []sim.EntityID, all map[sim.EntityID]T, at func(T) sim.Position) []sim.EntityID {
	var left []sim.EntityID
	for _, id := range ids {
		if zone.contains(at(all[id])) {
			delete(all, id)
		} else {
			left = append(left, id)
		}
	}
	return left
}

// villageOf finds the village of a world that may have been made with one. Its
// place follows from the seed, and since nobody can take it apart, it is there
// if and only if all of it is.
func villageOf(config sim.WorldConfig, ground sim.FertilityRules, state sim.WorldState) (*village, error) {
	v, err := findVillage(config, ground)
	if v == nil || err != nil {
		return nil, err
	}
	standing := 0
	for _, st := range state.Structures {
		if kind, ok := v.built[st.Position]; ok && kind == st.Kind {
			standing++
		}
	}
	if standing < len(v.built) {
		return nil, nil
	}
	return v, nil
}

// Why the server refuses an input for the village's sake.
const (
	refusedVillageGather = "it belongs to the village"
	refusedVillageBuild  = "nobody builds in the village"
)

// owns reports whether what stands in p is the village's. It may be asked of a
// world without one.
func (v *village) owns(p sim.Position) bool {
	if v == nil {
		return false
	}
	_, ok := v.built[p]
	return ok
}

// covers reports whether p is on the village's ground, where nobody builds: a
// wall there could shut people in, fill a house or bury the plot.
func (v *village) covers(p sim.Position) bool {
	return v != nil && v.zone.contains(p)
}

// spawn picks a free cell in the village, or returns nil when it is full.
func (v *village) spawn(g ground, given map[sim.Position]bool) *sim.Position {
	if v == nil {
		return nil
	}
	for _, cells := range [][]sim.Position{v.beds, v.floors, v.plot} {
		if p := g.freeCell(cells, given); p != nil {
			return p
		}
	}
	return nil
}
