package game

import (
	"net/http"
	"slices"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

func at(x, y int32) sim.Position { return sim.Position{X: x, Y: y} }

// groundWith is a 10x10 world seen by a person, with plants of the given
// energies.
func groundWith(creatures map[sim.Position]sim.EntityKind, structures map[sim.Position]sim.StructureKind, plants map[sim.Position]int64) ground {
	rules := sim.DefaultRules()
	w := sim.NewWorld("ground", sim.WorldConfig{Width: 10, Height: 10, RegionWidth: 10, RegionHeight: 10, Seed: 1})
	for p, kind := range creatures {
		w.AddCreature(sim.Creature{Kind: kind, Position: p, Energy: 10, Health: 1})
	}
	for p, kind := range structures {
		st := sim.Structure{Kind: kind, Position: p, Wood: 2}
		if kind == sim.StructureOutcrop {
			st.Wood, st.Stone = 0, 2
		}
		w.AddStructure(st)
	}
	for p, energy := range plants {
		w.AddPlant(sim.Plant{Position: p, Energy: energy, Health: 1})
	}
	state, pr := w.State(), newPlayRules(rules, sim.DefaultBehaviorRules())
	return ground{view: newTickView(pr, w.Config(), state, sim.StateHash{}), state: state, rules: pr}
}

func TestStepGoesAroundThings(t *testing.T) {
	type creatures = map[sim.Position]sim.EntityKind
	type structures = map[sim.Position]sim.StructureKind
	const sheep, tree, wall, door = sim.KindHerbivore, sim.StructureTree, sim.StructureWall, sim.StructureDoor
	me := at(5, 5)
	for name, tt := range map[string]struct {
		c      creatures
		s      structures
		dx, dy int32
		want   sim.Position // me means stay
	}{
		"nothing held":              {nil, nil, 0, 0, me},
		"open":                      {nil, nil, 1, 0, at(6, 5)},
		"open diagonal":             {nil, nil, -1, 1, at(4, 6)},
		"past a creature":           {creatures{at(6, 5): sheep}, nil, 1, 0, at(6, 4)},
		"past a tree":               {nil, structures{at(5, 4): tree}, 0, -1, at(4, 4)},
		"past an outcrop":           {nil, structures{at(5, 4): sim.StructureOutcrop}, 0, -1, at(4, 4)},
		"past a tree and creature":  {creatures{at(6, 4): sheep}, structures{at(6, 5): tree}, 1, 0, at(6, 6)},
		"not past a wall":           {nil, structures{at(6, 5): wall}, 1, 0, me},
		"along a wall":              {nil, structures{at(6, 4): wall, at(6, 5): wall}, 1, -1, at(5, 4)},
		"not through a corner":      {nil, structures{at(6, 5): wall, at(5, 4): wall}, 1, -1, me},
		"into a door":               {nil, structures{at(6, 5): door}, 1, 0, at(6, 5)},
		"past a door and a wall":    {nil, structures{at(6, 5): door, at(5, 4): wall}, 1, -1, at(6, 4)},
		"hoping a creature leaves":  {creatures{at(6, 4): sheep, at(6, 5): sheep, at(6, 6): sheep}, nil, 1, 0, at(6, 5)},
		"tree with no way round it": {creatures{at(6, 4): sheep, at(6, 6): sheep}, structures{at(6, 5): tree}, 1, 0, at(6, 4)},
	} {
		got, ok := groundWith(tt.c, tt.s, nil).step(me, tt.dx, tt.dy)
		if got != tt.want || ok != (tt.want != me) {
			t.Errorf("%s: step = %v, %v, want %v", name, got, ok, tt.want)
		}
	}
	if got, ok := groundWith(nil, nil, nil).step(at(0, 0), -1, 0); ok {
		t.Errorf("walked out of the world to %v", got)
	}
}

func TestFoodPrefersPreyThenTheBiggestPlant(t *testing.T) {
	me := at(5, 5)
	plants := map[sim.Position]int64{at(4, 4): 2, at(6, 6): 9, at(5, 7): 50}
	g := groundWith(nil, nil, plants)
	if f := g.food(me, 0); f == nil || g.state.Plants[f.Target].Position != at(6, 6) || f.Amount != g.rules.Bite {
		t.Errorf("food = %+v, want a bite of the plant at (6,6)", f)
	}
	g = groundWith(map[sim.Position]sim.EntityKind{at(5, 4): sim.KindHerbivore, at(4, 5): sim.KindPredator}, nil, plants)
	if f := g.food(me, 0); f == nil || g.state.Creatures[f.Target].Kind != sim.KindHerbivore {
		t.Errorf("food = %+v, want the herbivore", f)
	}
	g = groundWith(nil, map[sim.Position]sim.StructureKind{at(6, 5): sim.StructureWall, at(5, 6): sim.StructureWall}, map[sim.Position]int64{at(6, 6): 9})
	if f := g.food(me, 0); f != nil {
		t.Errorf("food = %+v past a closed corner", f)
	}
}

func TestHoldingCountsTapsAndIgnoresStaleRequests(t *testing.T) {
	right, left, none := holdRequest{DX: 1}, holdRequest{DX: -1}, holdRequest{}
	seq := func(r holdRequest, n uint64) holdRequest { r.Seq = n; return r }
	dx := func(h *holding) int32 { return h.take().DX }

	var h holding
	h.update(seq(right, 1))
	if dx(&h) != 1 || dx(&h) != 1 {
		t.Error("a held key stopped counting")
	}
	h.update(seq(none, 2))
	if dx(&h) != 0 {
		t.Error("a released key still counts")
	}
	// Pressed and released between two ticks: exactly one step.
	h.update(seq(left, 3))
	h.update(seq(none, 4))
	if dx(&h) != -1 || dx(&h) != 0 {
		t.Error("a tap is not one step")
	}
	// The release overtook the press: still one step, not a stuck key.
	h.update(seq(none, 6))
	h.update(seq(right, 5))
	if dx(&h) != 1 || dx(&h) != 0 {
		t.Error("a press that arrived after its release is not one step")
	}
	h.update(holdRequest{DX: 1, Use: true, Seq: 7})
	h.letGo()
	if got := h.take(); got.DX != 0 || got.Use {
		t.Errorf("after letting go: %+v", got)
	}
}

// One request, sent over HTTP before there is even a person, keeps that person
// walking tick after tick while the stream is open.
func TestHeldKeyWalksEveryTick(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{})
	j := h.join()
	for _, body := range []string{`{"hold":{"dx":2}}`, `{"hold":{"dy":-2}}`, `{"hold":{"x":1}}`} {
		if res := h.post("/game/input", j.Token, body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, res.StatusCode)
		}
	}
	res, err := http.Get(h.url + "/game/events?token=" + j.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	// Pressed before there is a person: it counts once there is one.
	if res := h.post("/game/input", j.Token, `{"hold":{"dx":1,"dy":0,"use":true,"seq":1}}`); res.StatusCode != http.StatusAccepted {
		t.Fatalf("hold: status %d", res.StatusCode)
	}
	h.tick(1)
	id := h.creatureOf(j.Token)
	moved := 0
	for range 4 {
		before, _ := w.Creature(id)
		h.tick(1)
		after, ok := w.Creature(id)
		if !ok {
			break
		}
		if after.Position != before.Position {
			moved++
		}
	}
	asked := 0
	for _, rec := range loadLog(t, h.dir).Records {
		asked += len(rec.Inputs.Move)
	}
	if moved == 0 || asked < moved {
		t.Fatalf("moved %d times, log has %d moves", moved, asked)
	}
}

// act runs one tick's worth of held keys for a person at (5,5).
func actAt(g ground, h holdRequest, grazing sim.EntityID) *session {
	for id, c := range g.state.Creatures {
		if c.Kind == sim.KindPerson {
			ses := &session{creature: id, grazing: grazing}
			h.Seq = 1
			ses.hold.update(h)
			g.act(ses)
			return ses
		}
	}
	panic("no person")
}

func TestGrazingTakesStandingStill(t *testing.T) {
	type creatures = map[sim.Position]sim.EntityKind
	plants := map[sim.Position]int64{at(5, 4): 9, at(4, 5): 7}
	g := groundWith(creatures{at(5, 5): sim.KindPerson}, nil, plants)
	if ses := actAt(g, holdRequest{DX: 1, Use: true}, 0); ses.feed != nil || ses.move == nil {
		t.Errorf("walking: feed %+v, move %v", ses.feed, ses.move)
	}
	ses := actAt(g, holdRequest{Use: true}, 0)
	if ses.feed == nil || g.state.Plants[ses.feed.Target].Position != at(5, 4) || ses.grazing != ses.feed.Target {
		t.Errorf("standing: feed %+v, grazing %d", ses.feed, ses.grazing)
	}
	// A meal stays with its plant, even once another is bigger.
	for id, p := range g.state.Plants {
		if p.Position == at(4, 5) {
			if ses := actAt(g, holdRequest{Use: true}, id); ses.feed == nil || ses.feed.Target != id {
				t.Errorf("left plant %d for %+v", id, ses.feed)
			}
		}
	}
	// Prey can be caught on the run.
	g = groundWith(creatures{at(5, 5): sim.KindPerson, at(7, 5): sim.KindHerbivore}, nil, plants)
	if ses := actAt(g, holdRequest{DX: 1, Use: true}, 0); ses.feed == nil || g.plant(ses.feed.Target) {
		t.Errorf("chasing: feed %+v, want the herbivore", ses.feed)
	}
}

func TestWorkKeepsToWhatWasPressed(t *testing.T) {
	type structures = map[sim.Position]sim.StructureKind
	me, next := at(5, 5), at(6, 5)
	for name, tt := range map[string]struct {
		s      structures
		wood   int64
		kind   string
		at     sim.Position
		gather bool
		build  bool
	}{
		"gather from a tree":        {structures{next: sim.StructureTree}, 0, pressGather, next, true, false},
		"tree is gone":              {nil, 10, pressGather, next, false, false},
		"tree with full arms":       {structures{next: sim.StructureTree}, 10, pressGather, next, false, false},
		"wall with full arms":       {structures{next: sim.StructureWall}, 10, pressGather, next, true, false},
		"build":                     {nil, 2, pressBuild, next, false, true},
		"wall stands":               {structures{next: sim.StructureWall}, 10, pressBuild, next, false, false},
		"too little wood":           {nil, 1, pressBuild, next, false, false},
		"own cell":                  {nil, 10, pressBuild, me, false, false},
		"too far":                   {nil, 10, pressBuild, at(7, 5), false, false},
		"past a closed corner":      {structures{next: sim.StructureWall, at(5, 6): sim.StructureWall}, 10, pressBuild, at(6, 6), false, false},
		"past one half of a corner": {structures{next: sim.StructureWall}, 10, pressBuild, at(6, 6), false, true},
		"door":                      {nil, 3, pressDoor, next, false, true},
		"too little for a door":     {nil, 2, pressDoor, next, false, false},
		"door stands":               {structures{next: sim.StructureDoor}, 10, pressDoor, next, false, false},
		"door with full arms":       {structures{next: sim.StructureDoor}, 10, pressGather, next, true, false},
		"past a door and a wall":    {structures{next: sim.StructureDoor, at(5, 6): sim.StructureWall}, 10, pressBuild, at(6, 6), false, true},
	} {
		gather, build := groundWith(nil, tt.s, nil).work(me, sim.Creature{Wood: tt.wood}, pressRequest{Kind: tt.kind, X: tt.at.X, Y: tt.at.Y})
		if (gather != nil) != tt.gather || (build != nil) != tt.build || build != nil && (build.X != tt.at.X || build.Y != tt.at.Y) {
			t.Errorf("%s: gather %v, build %v", name, gather, build)
		}
	}

	// Work reaches from where the step lands.
	g := groundWith(map[sim.Position]sim.EntityKind{me: sim.KindPerson}, structures{at(7, 4): sim.StructureTree}, nil)
	w := &pressRequest{Kind: pressGather, X: 7, Y: 4}
	if ses := actAt(g, holdRequest{Press: w}, 0); ses.gather != nil {
		t.Error("gathered from two cells away")
	}
	if ses := actAt(g, holdRequest{DX: 1, Press: w}, 0); ses.gather == nil {
		t.Error("did not gather after stepping into reach")
	}
}

// Every cell clicked between two ticks gets its turn, one a tick and in order,
// without waiting on those where there is nothing to do.
func TestQuickClicksAllCount(t *testing.T) {
	g := groundWith(map[sim.Position]sim.EntityKind{at(5, 5): sim.KindPerson}, nil, nil)
	var ses *session
	for id, c := range g.state.Creatures {
		c.Wood = 10
		g.state.Creatures[id] = c
		ses = &session{creature: id}
	}
	build := func(x, y int32) *pressRequest { return &pressRequest{Kind: pressBuild, X: x, Y: y} }
	for i, w := range []*pressRequest{build(6, 5), nil, build(9, 9), nil, build(5, 6), nil} {
		ses.hold.update(holdRequest{Press: w, Seq: uint64(i + 1)})
	}
	var got []sim.Position
	for range 4 {
		ses.gather, ses.build = nil, nil
		if g.act(ses); ses.build != nil {
			got = append(got, sim.Position{X: ses.build.X, Y: ses.build.Y})
		}
	}
	if !slices.Equal(got, []sim.Position{at(6, 5), at(5, 6)}) {
		t.Errorf("built at %v", got)
	}

	// Walking while a cell is pressed is not another press on it.
	var h holding
	h.update(holdRequest{Press: build(6, 5), Seq: 1})
	h.update(holdRequest{Press: build(6, 5), DX: 1, Seq: 2})
	if len(h.pressed) != 1 {
		t.Errorf("pressed %v", h.pressed)
	}
	h.letGo()
	if len(h.pressed) != 0 || h.take().Press != nil {
		t.Error("still working after letting go")
	}
}

// With a reach of 2, people strike prey two cells away, but not through or
// around walls, and the nearest comes first.
func TestStrikeFollowsTheEngine(t *testing.T) {
	type creatures = map[sim.Position]sim.EntityKind
	type structures = map[sim.Position]sim.StructureKind
	const sheep, wall = sim.KindHerbivore, sim.StructureWall
	me := at(5, 5)
	for name, tt := range map[string]struct {
		c    creatures
		s    structures
		want sim.Position // me means nothing
	}{
		"two away":            {creatures{at(7, 5): sheep}, nil, at(7, 5)},
		"three away":          {creatures{at(8, 5): sheep}, nil, me},
		"nearest first":       {creatures{at(3, 3): sheep, at(6, 6): sheep}, nil, at(6, 6)},
		"wall between":        {creatures{at(7, 5): sheep}, structures{at(6, 5): wall}, me},
		"one way past a wall": {creatures{at(7, 6): sheep}, structures{at(6, 5): wall}, at(7, 6)},
		"closed corner":       {creatures{at(7, 7): sheep}, structures{at(6, 5): wall, at(5, 6): wall}, me},
		"far closed corner":   {creatures{at(7, 7): sheep}, structures{at(7, 6): wall, at(6, 7): wall}, me},
	} {
		g := groundWith(tt.c, tt.s, nil)
		g.rules.Strike = 2
		got := me
		if f := g.food(me, 0); f != nil {
			got = g.state.Creatures[f.Target].Position
		}
		if got != tt.want {
			t.Errorf("%s: struck at %v, want %v", name, got, tt.want)
		}
	}
	// Plants are still eaten from next to them.
	g := groundWith(nil, nil, map[sim.Position]int64{at(7, 5): 9})
	g.rules.Strike = 2
	if f := g.food(me, 0); f != nil {
		t.Errorf("ate a plant two cells away: %+v", f)
	}
}

func TestUseKeyPicksTheMostUsefulThing(t *testing.T) {
	type creatures = map[sim.Position]sim.EntityKind
	type structures = map[sim.Position]sim.StructureKind
	me, use := at(5, 5), holdRequest{Use: true}
	person := creatures{me: sim.KindPerson}
	tree := structures{at(5, 4): sim.StructureTree}
	plants := map[sim.Position]int64{at(4, 5): 9}

	g := groundWith(creatures{me: sim.KindPerson, at(5, 6): sim.KindHerbivore}, tree, plants)
	if ses := actAt(g, use, 0); ses.feed == nil || g.plant(ses.feed.Target) || ses.gather != nil {
		t.Errorf("by prey, a plant and a tree: feed %+v, gather %+v", ses.feed, ses.gather)
	}
	g = groundWith(person, tree, plants)
	if ses := actAt(g, use, 0); ses.feed == nil || ses.gather != nil {
		t.Errorf("by a plant and a tree: feed %+v, gather %+v", ses.feed, ses.gather)
	}
	// Walking, they cannot graze, but can take wood on the way past.
	if ses := actAt(g, holdRequest{DY: 1, Use: true}, 0); ses.feed != nil || ses.gather != nil {
		t.Errorf("walked away from the tree: feed %+v, gather %+v", ses.feed, ses.gather)
	}
	if ses := actAt(g, holdRequest{DX: 1, Use: true}, 0); ses.feed != nil || ses.gather == nil {
		t.Errorf("walking past the tree: feed %+v, gather %+v", ses.feed, ses.gather)
	}
	g.rules.Full = 10 // what the person has
	if ses := actAt(g, use, 0); ses.feed != nil || ses.gather == nil {
		t.Errorf("full: feed %+v, gather %+v", ses.feed, ses.gather)
	}
	// It never takes a shelter down.
	g = groundWith(person, structures{at(5, 4): sim.StructureWall}, nil)
	if ses := actAt(g, use, 0); ses.gather != nil || ses.build != nil {
		t.Errorf("by a wall: gather %+v", ses.gather)
	}
}

// Pressing on prey follows it, and strikes it once it is in reach.
func TestPressingOnFoodFollowsIt(t *testing.T) {
	type creatures = map[sim.Position]sim.EntityKind
	g := groundWith(creatures{at(5, 5): sim.KindPerson, at(8, 5): sim.KindHerbivore, at(5, 4): sim.KindHerbivore}, nil, map[sim.Position]int64{at(4, 5): 9})
	g.rules.Strike = 2
	id := g.in(at(8, 5))[0].id
	press := &pressRequest{Kind: pressEat, Target: id}
	if ses := actAt(g, holdRequest{Press: press}, 0); ses.feed != nil {
		t.Errorf("struck %+v from too far", ses.feed)
	}
	if ses := actAt(g, holdRequest{DX: 1, Press: press}, 0); ses.feed == nil || ses.feed.Target != id {
		t.Errorf("stepped into reach: feed %+v, want %d", ses.feed, id)
	}
	plant := &pressRequest{Kind: pressEat, Target: g.in(at(4, 5))[0].id}
	if ses := actAt(g, holdRequest{Press: plant}, 0); ses.feed == nil || ses.feed.Target != plant.Target || ses.feed.Amount == 0 || ses.grazing != plant.Target {
		t.Errorf("pressed on a plant: feed %+v", ses.feed)
	}
	for _, p := range []pressRequest{{Kind: "dig"}, {Kind: pressEat}} {
		if (holdRequest{Press: &p}).validate() == nil {
			t.Errorf("accepted %+v", p)
		}
	}
}

// A press plants while there is a seed and bare ground to put it in, from
// where the step lands, and does nothing once the plant stands.
func TestPressingPlants(t *testing.T) {
	type structures = map[sim.Position]sim.StructureKind
	me, next := at(5, 5), at(6, 5)
	press := func(p sim.Position) pressRequest { return pressRequest{Kind: pressPlant, X: p.X, Y: p.Y} }
	for name, tt := range map[string]struct {
		s      structures
		plants map[sim.Position]int64
		seeds  int64
		at     sim.Position
		want   bool
	}{
		"bare ground":            {nil, nil, 1, next, true},
		"no seeds":               {nil, nil, 0, next, false},
		"a plant stands":         {nil, map[sim.Position]int64{next: 1}, 1, next, false},
		"in a doorway":           {structures{next: sim.StructureDoor}, nil, 1, next, false},
		"own cell":               {nil, nil, 1, me, false},
		"too far":                {nil, nil, 1, at(7, 5), false},
		"past a closed corner":   {structures{next: sim.StructureWall, at(5, 6): sim.StructureWall}, nil, 1, at(6, 6), false},
		"past a door and a wall": {structures{next: sim.StructureDoor, at(5, 6): sim.StructureWall}, nil, 1, at(6, 6), true},
	} {
		got := groundWith(nil, tt.s, tt.plants).planting(me, tt.seeds, press(tt.at))
		if (got != nil) != tt.want || got != nil && *got != tt.at {
			t.Errorf("%s: planting at %v, want %v", name, got, tt.want)
		}
	}

	g := groundWith(map[sim.Position]sim.EntityKind{me: sim.KindPerson}, nil, nil)
	for id, c := range g.state.Creatures {
		c.Seeds = 1
		g.state.Creatures[id] = c
	}
	w := press(at(7, 4))
	if ses := actAt(g, holdRequest{Press: &w}, 0); ses.plant != nil {
		t.Error("planted two cells away")
	}
	if ses := actAt(g, holdRequest{DX: 1, Press: &w}, 0); ses.plant == nil || ses.gather != nil || ses.build != nil {
		t.Error("did not plant after stepping into reach")
	}
}

// Wood and stone have their own room: the use key takes whichever there is
// room for, and an outcrop needs room for stone whatever the wood.
func TestStoneAndWoodHaveTheirOwnRoom(t *testing.T) {
	me, left, right := at(5, 5), at(4, 5), at(6, 5)
	g := groundWith(nil, map[sim.Position]sim.StructureKind{left: sim.StructureTree, right: sim.StructureOutcrop}, nil)
	for name, tt := range map[string]struct {
		wood, stone int64
		use         sim.StructureKind // zero means nothing
		press       bool              // whether pressing on the outcrop works
	}{
		"empty hands":        {0, 0, sim.StructureTree, true},
		"full of wood":       {10, 0, sim.StructureOutcrop, true},
		"full of stone":      {0, 10, sim.StructureTree, false},
		"full of everything": {10, 10, 0, false},
	} {
		c := sim.Creature{Wood: tt.wood, Stone: tt.stone}
		var used sim.StructureKind
		if f := g.material(me, c); f != nil {
			used = g.state.Structures[f.Target].Kind
		}
		gather, build := g.work(me, c, pressRequest{Kind: pressGather, X: right.X, Y: right.Y})
		if used != tt.use || (gather != nil) != tt.press || build != nil {
			t.Errorf("%s: the use key takes from %v, pressing on the outcrop gives %v, %v", name, used, gather, build)
		}
	}
}

// A plant too small to feed anyone raw is left to grow, and beside a hearth it
// is food already. The hearth itself stands in the way and takes both wood and
// stone.
func TestEatingBesideAHearth(t *testing.T) {
	me, plant, next := at(5, 5), at(4, 5), at(6, 5)
	raw := groundWith(nil, nil, map[sim.Position]int64{plant: 8})
	cooked := groundWith(nil, map[sim.Position]sim.StructureKind{next: sim.StructureHearth}, map[sim.Position]int64{plant: 8})
	raw.rules.RawShare, raw.rules.CookedShare = 12, 25
	cooked.rules.RawShare, cooked.rules.CookedShare = 12, 25
	raw.rules.Bite, cooked.rules.Bite = 225, 225
	if f := raw.food(me, 0); f != nil {
		t.Errorf("eats %+v raw, for nothing", f)
	}
	if f := cooked.food(me, 0); f == nil {
		t.Error("does not eat beside the hearth")
	}
	if !cooked.blocked(next) {
		t.Error("walks through a hearth")
	}
	press := pressRequest{Kind: pressHearth, X: next.X, Y: next.Y}
	if _, build := raw.work(me, sim.Creature{Wood: 4, Stone: 6}, press); build == nil || build.intent(1).Kind != sim.StructureHearth {
		t.Errorf("pressing for a hearth: %+v", build)
	}
	if _, build := raw.work(me, sim.Creature{Wood: 4, Stone: 5}, press); build != nil {
		t.Error("built a hearth for too little stone")
	}
}

// A bed takes both wood and stone, people walk onto it, and the use key leaves
// it alone.
func TestPressingForABed(t *testing.T) {
	me, next := at(5, 5), at(6, 5)
	press := pressRequest{Kind: pressBed, X: next.X, Y: next.Y}
	for _, tt := range []struct {
		wood, stone int64
		want        bool
	}{{4, 8, true}, {3, 8, false}, {4, 7, false}} {
		gather, build := groundWith(nil, nil, nil).work(me, sim.Creature{Wood: tt.wood, Stone: tt.stone}, press)
		if gather != nil || (build != nil) != tt.want || build != nil && build.intent(1).Kind != sim.StructureBed {
			t.Errorf("with %d wood and %d stone: %v, %v", tt.wood, tt.stone, gather, build)
		}
	}
	g := groundWith(nil, map[sim.Position]sim.StructureKind{next: sim.StructureBed}, nil)
	if _, build := g.work(me, sim.Creature{Wood: 9, Stone: 9}, press); build != nil {
		t.Error("built a bed on a bed")
	}
	if to, ok := g.step(me, 1, 0); !ok || to != next {
		t.Errorf("walking onto a bed: %v, %v", to, ok)
	}
	if f := g.material(me, sim.Creature{}); f != nil {
		t.Error("the use key takes a bed apart")
	}
}

// A press on a plant to gather harvests it, until no more can be carried. The
// use key eats carried food before plants, but prey before both.
func TestHarvestingAndEatingCarriedFood(t *testing.T) {
	me := at(5, 5)
	g := groundWith(map[sim.Position]sim.EntityKind{me: sim.KindPerson}, nil, map[sim.Position]int64{at(5, 4): 9})
	g.rules.FoodCarry = 100
	var id sim.EntityID
	for id = range g.state.Creatures {
	}
	act := func(food int64, h holdRequest) *session {
		c := g.state.Creatures[id]
		c.Food = food
		g.state.Creatures[id] = c
		ses := &session{creature: id}
		ses.hold.now = h
		g.act(ses)
		return ses
	}
	press := holdRequest{Press: &pressRequest{Kind: pressGather, X: 5, Y: 4}}
	if ses := act(0, press); ses.gather == nil || ses.gather.Target != g.plantAt(at(5, 4)) {
		t.Errorf("harvest = %+v", ses.gather)
	}
	if ses := act(100, press); ses.gather != nil {
		t.Errorf("harvests with full arms: %+v", ses.gather)
	}
	if ses := act(30, holdRequest{Use: true}); ses.feed == nil || ses.feed.Target != id || ses.feed.Amount != 30 {
		t.Errorf("eats %+v, want the 30 carried", ses.feed)
	}
	if ses := act(0, holdRequest{Use: true}); ses.feed == nil || ses.feed.Target != g.plantAt(at(5, 4)) {
		t.Errorf("eats %+v, want the plant", ses.feed)
	}
}
