package game

import (
	"fmt"
	"math"
	"slices"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Villages: separate houses with beds, a walled field and a storehouse, built once
// when the world is made. There are two, where there is room. The first has a big
// field and nobody who knows how to break stone, and players without a bed of
// their own start there. The second has rocks at hand and little more than half the field.
//
// It is ordinary structures and plants, so the engine knows nothing of it. What
// makes it a village is the zone: the server drops inputs that would take a
// village structure apart or build in its way before they reach the engine, for
// players and bots alike. Where it is follows from the world's seed and rules,
// so a server that loads a checkpoint finds it again without storing anything.

// villagePlans are the villages seen from above: W wall, D door, B bed, H hearth, S store, p a plant,
// ',' floor of the field, '.' floor of a house, 's' floor of the storehouse, 'k' where its keeper
// stands, ' ' open street.
var villagePlans = [][]string{{
	"WWWWW  WWWWW  WWWWW",
	"WB.BW  WB.BW  WB.BW",
	"W...W  W...W  W...W",
	"WWDWW  WWDWW  WWDWW",
	"                   ",
	"WWWWWDWWWWW WWWDWWW",
	"Wpppp,ppppW WsssssW",
	"Wpppp,ppppW WsssssW",
	"W,H,,,,,,,D DssSssW",
	"Wpppp,ppppW WsskssW",
	"Wpppp,ppppW WsssssW",
	"Wpppp,ppppW WWWDWWW",
	"WWWWWDWWWWW        ",
	"                   ",
	"WWDWW  WWDWW  WWDWW",
	"W...W  W...W  W...W",
	"WB.BW  WB.BW  WB.BW",
	"WWWWW  WWWWW  WWWWW",
}, {
	"WWWWW  WWWWW  WWWWW",
	"WB.BW  WB.BW  WB.BW",
	"W...W  W...W  W...W",
	"WWDWW  WWDWW  WWDWW",
	"                   ",
	"WWWWWDWWWWW WWWDWWW",
	"Wpppp,ppppW WsssssW",
	"Wpp,,,,,ppW WsssssW",
	"W,H,,,,,,,D DssSssW",
	"Wp,,,,,,,pW WsskssW",
	"Wpppp,ppppW WsssssW",
	"Wpp,,,,,ppW WWWDWWW",
	"WWWWWDWWWWW        ",
	"                   ",
	"WWDWW  WWDWW  WWDWW",
	"W...W  W...W  W...W",
	"WB.BW  WB.BW  WB.BW",
	"WWWWW  WWWWW  WWWWW",
}}

var villageNames = []string{"Millfield", "Cragend"}

const (
	// nearestVillage and farthestVillage bound how many cells lie between two
	// villages: too far to see one from the other, and near enough to go there
	// and back several times a day.
	nearestVillage, farthestVillage = 18, 45
	// quarry is how near its rocks the second village wants to be. New outcrops
	// come up anywhere on rock, so it needs a lot of it around or runs out.
	quarry = 15
)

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
	name  string
	zone  zoneJSON
	built map[sim.Position]sim.StructureKind
	// beds, floors and plot are where people can appear: in bed, or else
	// elsewhere indoors, or else in the plot.
	beds, floors, plot []sim.Position
	// shop is the floor of the storehouse, and counter where its keeper stands,
	// next to the store.
	shop    []sim.Position
	counter sim.Position
	plants  []sim.Position
	store   sim.Position
}

// villages are a world's villages, in the order of villagePlans.
type villages []*village

func villageIn(zone zoneJSON, plan int) *village {
	v := &village{name: villageNames[plan], zone: zone, built: map[sim.Position]sim.StructureKind{}}
	for y, row := range villagePlans[plan] {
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
			case 's':
				v.shop = append(v.shop, p)
			case 'k':
				v.shop, v.counter = append(v.shop, p), p
			case '.':
				v.floors = append(v.floors, p)
			}
		}
	}
	return v
}

// findVillages picks where a world's villages go, from its water, rock and
// fertility alone. The ground must be dry and free of rock, with a dry cell all
// around so that the village never blocks the way along a bank. Of such places
// the first village takes the one with the most meadow, close to water, and the
// second, at some distance, the one with the most rock around it. It returns
// none when there is no such place, as in a very small world.
func findVillages(config sim.WorldConfig, ground sim.FertilityRules) (villages, error) {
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
	width, height := int32(len(villagePlans[0][0])), int32(len(villagePlans[0]))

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

	// place returns the place with the best score, or false without any.
	place := func(score func(x, y int32) (int32, bool)) (zoneJSON, bool) {
		best, at := int32(math.MinInt32), zoneJSON{Width: width, Height: height}
		for y := int32(1); y+height < h; y++ {
			for x := int32(1); x+width < w; x++ {
				if water(x-1, y-1, x+width+1, y+height+1) > 0 || rock(x, y, x+width, y+height) > 0 {
					continue
				}
				if n, ok := score(x, y); ok && n > best { // the first one wins a draw
					best, at.X, at.Y = n, x, y
				}
			}
		}
		return at, best > math.MinInt32
	}
	first, ok := place(func(x, y int32) (int32, bool) {
		score := 2 * meadow(x, y, x+width, y+height)
		// A place without water within nearWater steps loses to one with a
		// tenth less meadow.
		const nearWater = 6
		if water(x-nearWater, y-nearWater, x+width+nearWater, y+height+nearWater) == 0 {
			score -= 2 * width * height / 10
		}
		return score, true
	})
	if !ok {
		return nil, nil
	}
	found := villages{villageIn(first, 0)}
	second, ok := place(func(x, y int32) (int32, bool) {
		apart := max(x-first.X-width, first.X-x-width, y-first.Y-height, first.Y-y-height)
		stone := rock(x-quarry, y-quarry, x+width+quarry, y+height+quarry)
		return stone - 2*apart, apart >= nearestVillage && apart <= farthestVillage && stone > 0
	})
	if ok {
		found = append(found, villageIn(second, 1))
	}
	return found, nil
}

// buildVillages puts s.Villages villages into a new world. Whatever was placed on
// their ground makes way. Without a place for them the world stays as it is.
func buildVillages(w *sim.World, s WorldSettings) (*sim.World, error) {
	all, err := findVillages(w.Config(), s.Fertility)
	if err != nil {
		return nil, err
	}
	for _, v := range all[:min(len(all), s.Villages)] {
		if w, err = v.build(w, s); err != nil {
			return nil, err
		}
	}
	return w, nil
}

func (v *village) build(w *sim.World, s WorldSettings) (*sim.World, error) {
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
				st.Food, st.Wood, st.Stone = s.StoreFood, s.StoreWood, s.StoreStone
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

// villagesOf finds the villages of a world that may have been made with some.
// Their places follow from the seed, and since nobody can take one apart, it is
// there if and only if all of it is.
func villagesOf(config sim.WorldConfig, ground sim.FertilityRules, state sim.WorldState) (villages, error) {
	places, err := findVillages(config, ground)
	if err != nil {
		return nil, err
	}
	var found villages
	for _, v := range places {
		standing := 0
		for _, st := range state.Structures {
			if kind, ok := v.built[st.Position]; ok && kind == st.Kind {
				standing++
			}
		}
		if standing == len(v.built) {
			found = append(found, v)
		}
	}
	return found, nil
}

// Why the server refuses an input for the village's sake.
const (
	refusedVillageGather = "it belongs to the village"
	refusedVillageBuild  = "nobody builds in the village"
)

// indoors returns every cell of the village that no animal gets to.
func (v *village) indoors() []sim.Position {
	return slices.Concat(v.beds, v.floors, v.plot, v.shop)
}

// roofed returns the cells of its houses and storehouse, for clients to draw.
func (v *village) roofed() []sim.Position {
	return slices.Concat(v.beds, v.floors, v.shop, []sim.Position{v.store})
}

// owns reports whether what stands in p is a village's.
func (vs villages) owns(p sim.Position) bool {
	return slices.ContainsFunc(vs, func(v *village) bool {
		_, ok := v.built[p]
		return ok
	})
}

// covers reports whether p is on a village's ground, where nobody builds: a
// wall there could shut people in, fill a house or bury the plot.
func (vs villages) covers(p sim.Position) bool {
	return slices.ContainsFunc(vs, func(v *village) bool { return v.zone.contains(p) })
}

// spawn picks a free cell in the first village, or returns nil when it is full
// or there is none.
func (vs villages) spawn(g ground, given map[sim.Position]bool) *sim.Position {
	if len(vs) == 0 {
		return nil
	}
	for _, cells := range [][]sim.Position{vs[0].beds, vs[0].floors, vs[0].plot} {
		if p := g.freeCell(cells, given); p != nil {
			return p
		}
	}
	return nil
}
