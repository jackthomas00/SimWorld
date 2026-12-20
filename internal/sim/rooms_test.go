package sim

import (
	"reflect"
	"slices"
	"testing"
)

func bed(p Position) Structure {
	return Structure{Kind: StructureBed, Position: p, Wood: 4, Stone: 8}
}

// plan builds the structures a drawing shows: W wall, D door, B bed, T tree.
func plan(rows ...string) []Structure {
	var out []Structure
	for y, row := range rows {
		for x, c := range row {
			p := pos(int32(x), int32(y))
			switch c {
			case 'W':
				out = append(out, wall(p))
			case 'D':
				out = append(out, door(p))
			case 'B':
				out = append(out, bed(p))
			case 'T':
				out = append(out, tree(p, 1))
			}
		}
	}
	return out
}

func roomsOf(config WorldConfig, structures []Structure) *Rooms {
	w := NewWorld("rooms", config)
	for _, st := range structures {
		w.AddStructure(st)
	}
	return NewRooms(w.Config(), w.State())
}

func TestRooms(t *testing.T) {
	config := WorldConfig{Width: 30, Height: 30, RegionWidth: 30, RegionHeight: 30}
	for name, tt := range map[string]struct {
		rows []string
		at   Position
		want int // cells, 0 for no room
	}{
		"walls and a door": {[]string{"WWWW", "W..D", "W..W", "WWWW"}, pos(1, 1), 4},
		"open corners":     {[]string{".WW.", "W..D", "W..W", ".WW."}, pos(2, 2), 4}, // diagonals stay shut
		"from outside":     {[]string{"WWWW", "W..D", "W..W", "WWWW"}, pos(6, 6), 0},
		"in the doorway":   {[]string{"WWWW", "W..D", "W..W", "WWWW"}, pos(3, 1), 0},
		"a gap":            {[]string{"WWWW", "W...", "W..W", "WWWW"}, pos(1, 1), 0},
		"a diagonal gap":   {[]string{"WWW.", "W...", "W..W", "WWWW"}, pos(1, 2), 0},
		"on the bed":       {[]string{"WWWW", "WB.D", "W..W", "WWWW"}, pos(1, 1), 4},
		"behind the bed":   {[]string{"WWWWW", "W.B.D", "WWWWW"}, pos(1, 1), 3},
		"a bed for a wall": {[]string{"WWWW", "W..B", "W..W", "WWWW"}, pos(1, 1), 0},
		"trees":            {[]string{"TTTT", "T..T", "TTTT"}, pos(1, 1), 2},
		"the world's edge": {[]string{"..W", "..D", "WWW"}, pos(0, 0), 4},
		"nothing built":    {nil, pos(1, 1), 0},
		"off the map":      {nil, pos(-1, 1), 0},
	} {
		got := roomsOf(config, plan(tt.rows...)).At(tt.at)
		if len(got) != tt.want || len(got) > 0 && got[0] != tt.at {
			t.Errorf("%s: room %v, want %d cells", name, got, tt.want)
		}
	}
}

// A room holds up to MaxRoom cells, and one more makes it open ground.
func TestRoomsHaveALimit(t *testing.T) {
	config := WorldConfig{Width: MaxRoom + 5, Height: 2, RegionWidth: MaxRoom + 5, RegionHeight: 2}
	for length, want := range map[int32]int{MaxRoom: MaxRoom, MaxRoom + 1: 0} {
		var structures []Structure
		for x := range length {
			structures = append(structures, wall(pos(x, 1)))
		}
		structures = append(structures, wall(pos(length, 0)))
		if got := roomsOf(config, structures).At(pos(3, 0)); len(got) != want {
			t.Errorf("a space of %d cells: room of %d, want %d", length, len(got), want)
		}
	}
}

// Immigrants arrive everywhere but in closed rooms, so nobody finds a predator
// in their home that no wall could have kept out.
func TestNobodyWandersIntoARoom(t *testing.T) {
	config := WorldConfig{Width: 16, Height: 16, RegionWidth: 16, RegionHeight: 16, Seed: 5}
	rules := DefaultRules()
	rules.Immigration = ImmigrationRules{
		Herbivore: Immigration{Floor: 1000, PerTick: 200, Energy: 1000},
		Predator:  Immigration{Floor: 1000, PerTick: 200, Energy: 1000},
	}
	w := NewWorld("rooms", config, WithRules(rules))
	for _, st := range plan("WWWWWW", "W....W", "W.B..D", "W....W", "WWWWWW") {
		w.AddStructure(st)
	}
	for range 8 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	creatures := w.CreatureList()
	if len(creatures) < 150 {
		t.Fatalf("only %d creatures arrived", len(creatures))
	}
	for _, c := range creatures {
		if c.Position.X < 6 && c.Position.Y < 5 {
			t.Fatalf("%v arrived inside at %v", c.Kind, c.Position)
		}
	}
}

// People walk onto a bed and nothing else does.
func TestBedsLetOnlyPeopleIn(t *testing.T) {
	for kind, want := range map[EntityKind]MoveRejection{
		KindPerson: MoveAccepted, KindHerbivore: MoveRejectedStructure, KindPredator: MoveRejectedStructure,
	} {
		who := Creature{Kind: kind, Position: pos(2, 2), Energy: 10, Health: 1}
		if kind == KindPerson {
			who.Controller = 1
		}
		w := worldWith([]Structure{bed(pos(3, 2))}, []Creature{who})
		state := w.State()
		result, err := resolveMovement(w.Config(), &state, []MoveIntent{{ActorID: 1, To: pos(3, 2)}}, MovementRules{})
		if err != nil || result.Outcomes[0].Result != want {
			t.Errorf("%v onto a bed: %v, %v; want %v", kind, result.Outcomes, err, want)
		}
	}
}

// A bed costs wood and stone, holds both, and gives back first one and then
// the other. None appears or vanishes.
func TestBuildingAndTakingDownBeds(t *testing.T) {
	rules := DefaultRules().Work
	rules.Gather, rules.Carry, rules.StoneCarry, rules.BedWood, rules.BedStone = 2, 10, 10, 3, 5
	me := carrying(personAt(pos(2, 2), 1), 4)
	me.Stone = 4
	w := workWorld([]Creature{me}, []Structure{outcrop(pos(1, 2), 1)}, rules)
	s := w.State()
	id, rock := s.CreatureIDs[0], s.StructureIDs[0]
	build := buildBy(1, id, pos(3, 2))
	build.Intent.Kind = StructureBed
	if o := stepWith(t, w, TickInputs{Build: []PlayerBuild{build}}).Build[0]; o.Phase != WorkRejectedNotEnoughStone {
		t.Fatalf("a bed for 4 stone: %v", o.Phase)
	}
	stepWith(t, w, TickInputs{Gather: []PlayerGather{gatherBy(1, id, rock)}})
	if o := stepWith(t, w, TickInputs{Build: []PlayerBuild{build}}).Build[0]; !o.Succeeded() {
		t.Fatalf("build a bed: %v", o.Reason())
	}
	s = w.State()
	made := s.Structures[s.StructureIDs[0]]
	if c := s.Creatures[id]; made.Kind != StructureBed || made.Wood != 3 || made.Stone != 5 || c.Wood != 1 || c.Stone != 0 {
		t.Fatalf("made %+v, leaving %+v", made, c)
	}
	for i := 0; len(w.State().StructureIDs) > 0; i++ {
		if o := stepWith(t, w, TickInputs{Gather: []PlayerGather{gatherBy(1, id, made.ID)}}).Gather[0]; !o.Succeeded() || i > 5 {
			t.Fatalf("taking down the bed, turn %d: %v", i, o.Reason())
		}
		if s := w.State(); totalWood(s) != 4 || totalStone(s) != 5 {
			t.Fatalf("turn %d: %d wood and %d stone in the world, want 4 and 5", i, totalWood(s), totalStone(s))
		}
	}

	rules.BedWood, rules.BedStone = 0, 0
	w = workWorld([]Creature{carrying(personAt(pos(2, 2), 1), 10)}, nil, rules)
	build.Intent.ActorID = w.State().CreatureIDs[0]
	if o := stepWith(t, w, TickInputs{Build: []PlayerBuild{build}}).Build[0]; o.Phase != WorkRejectedNoBeds {
		t.Fatalf("a bed in a world without: %v", o.Phase)
	}
	for _, bad := range []WorkRules{
		{Gather: 1, Carry: 5, WallWood: 1, BedWood: 6}, {Gather: 1, Carry: 5, WallWood: 1, BedStone: 1}, {Gather: 1, Carry: 5, WallWood: 1, BedWood: -1},
	} {
		if bad.validate() == nil {
			t.Errorf("%+v is valid", bad)
		}
	}
}

// A join appears on the cell it names when that is free or an empty bed, and
// anywhere else otherwise. Two joins never share a cell.
func TestJoinsMayNameACell(t *testing.T) {
	at := func(x, y int32) *Position { p := pos(x, y); return &p }
	w, _ := inputWorld(t, []Creature{herbivoreAt(pos(3, 3))})
	for _, st := range []Structure{bed(pos(5, 5)), wall(pos(6, 6))} {
		w.AddStructure(st)
	}
	report := stepWith(t, w, TickInputs{Joins: []Join{
		{1, at(5, 5)}, {2, at(7, 7)}, {3, at(5, 5)}, {4, at(7, 7)}, {5, at(3, 3)}, {6, at(6, 6)}, {7, at(-1, 50)}, {8, nil},
	}})
	seen := map[Position]bool{}
	for i, o := range report.Joins {
		c, ok := w.Creature(o.Creature)
		if !o.Accepted() || !ok || seen[c.Position] {
			t.Fatalf("join %+v: %v at %v", o.Input, o.Result, c.Position)
		}
		seen[c.Position] = true
		if got := o.Input.At != nil && c.Position == *o.Input.At; got != (i < 2) {
			t.Errorf("join %+v landed at %v", o.Input, c.Position)
		}
		if i > 0 && c.Position == pos(5, 5) {
			t.Errorf("join %+v took someone's bed", o.Input)
		}
	}
}

// Naming a cell does not move anyone else: each join draws whether or not its
// draw is used.
func TestNamedJoinsReplay(t *testing.T) {
	w, _ := inputWorld(t, nil)
	w.AddStructure(bed(pos(5, 5)))
	start, err := w.Checkpoint()
	if err != nil {
		t.Skip(err)
	}
	home := pos(5, 5)
	joins := []Join{{Player: 2}, {Player: 1, At: &home}, {Player: 3, At: &home}}
	rec, _, err := w.StepRecorded(TickInputs{Joins: joins})
	if err != nil {
		t.Fatal(err)
	}
	again := restoreForTest(t, start)
	slices.Reverse(joins)
	if _, err := again.StepWith(TickInputs{Joins: joins}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.State(), w.State()) {
		t.Fatal("the order of joins changed the result")
	}
	if n, err := Replay(restoreForTest(t, start), []TickRecord{rec}); err != nil || n != 1 {
		t.Fatalf("replayed %d: %v", n, err)
	}
}

func BenchmarkRooms(b *testing.B) {
	w := NewWorld("rooms", WorldConfig{Width: 256, Height: 256, RegionWidth: 256, RegionHeight: 256})
	var beds []Position
	for y := int32(0); y < 250; y += 8 {
		for x := int32(0); x < 250; x += 8 {
			for _, st := range plan("WWWWWW", "WB...W", "W....D", "W....W", "WWWWWW") {
				st.Position.X += x
				st.Position.Y += y
				w.AddStructure(st)
			}
			beds = append(beds, pos(x+1, y+1))
		}
	}
	state := w.State()
	b.ReportMetric(float64(len(beds)), "beds")
	for b.Loop() {
		rooms := NewRooms(w.Config(), state)
		for _, p := range beds {
			if len(rooms.At(p)) != 12 {
				b.Fatal("not a room")
			}
		}
	}
}
