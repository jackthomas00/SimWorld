package game

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// viewEventJSON is a tick event as a client reads it.
type viewEventJSON struct {
	Tick   sim.Tick `json:"tick"`
	Hash   string   `json:"hash"`
	Width  int32    `json:"width"`
	Height int32    `json:"height"`
	View   struct {
		X0, Y0, X1, Y1 int32
	} `json:"view"`
	Full       bool            `json:"full"`
	Creatures  []seenCreature  `json:"creatures"`
	Plants     []seenPlant     `json:"plants"`
	Structures []structureJSON `json:"structures"`
	Removed    []sim.EntityID  `json:"removed"`
}

// seenCreature and seenPlant are entities at either level of detail: Energy
// is set for exact ones, Weak or Stage for coarse ones.
type seenCreature struct {
	ID         sim.EntityID   `json:"id"`
	Kind       sim.EntityKind `json:"kind"`
	X          int32          `json:"x"`
	Y          int32          `json:"y"`
	Energy     *int64         `json:"energy"`
	Weak       bool           `json:"weak"`
	Health     int32          `json:"health"`
	Wood       int64          `json:"wood"`
	Hunting    bool           `json:"hunting"`
	Controller sim.PlayerID   `json:"controller"`
}

type seenPlant struct {
	ID     sim.EntityID `json:"id"`
	X      int32        `json:"x"`
	Y      int32        `json:"y"`
	Energy *int64       `json:"energy"`
	Stage  *int64       `json:"stage"`
}

// comparable copies, with pointers resolved.
type cmpCreature struct {
	ID         sim.EntityID
	Kind       sim.EntityKind
	X, Y       int32
	Energy     int64
	Exact      bool
	Weak       bool
	Health     int32
	Wood       int64
	Hunting    bool
	Controller sim.PlayerID
}

type cmpPlant struct {
	ID     sim.EntityID
	X, Y   int32
	Energy int64
	Exact  bool
	Stage  int64
	Staged bool
}

func (c seenCreature) cmp() cmpCreature {
	out := cmpCreature{ID: c.ID, Kind: c.Kind, X: c.X, Y: c.Y, Weak: c.Weak, Health: c.Health, Wood: c.Wood, Hunting: c.Hunting, Controller: c.Controller}
	if c.Energy != nil {
		out.Energy, out.Exact = *c.Energy, true
	}
	return out
}

func (p seenPlant) cmp() cmpPlant {
	out := cmpPlant{ID: p.ID, X: p.X, Y: p.Y}
	if p.Energy != nil {
		out.Energy, out.Exact = *p.Energy, true
	}
	if p.Stage != nil {
		out.Stage, out.Staged = *p.Stage, true
	}
	return out
}

func decodeViewEvent(t *testing.T, event []byte) viewEventJSON {
	t.Helper()
	s := string(event)
	if !strings.HasPrefix(s, "event: tick\ndata: ") || !strings.HasSuffix(s, "\n\n") {
		t.Fatalf("not one SSE tick event: %.80q", s)
	}
	var e viewEventJSON
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(s, "event: tick\ndata: "), "\n\n")), &e); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return e
}

// The test worlds use the engine's default rules.
var testPlayRules = newPlayRules(sim.DefaultRules(), sim.DefaultBehaviorRules())

func TestPlayRulesFollowTheWorld(t *testing.T) {
	want := playRules{Bite: 3, Upkeep: 1, StepCost: 1, Full: 40, Strike: 1, Carry: 10, WallWood: 2, DoorWood: 3, StoneCarry: 10, BedWood: 4, BedStone: 8, HearthWood: 4, HearthStone: 6, RawShare: 100, CookedShare: 100, PlantGrowth: 1, SeedCarry: 5, Health: 1, Sense: sim.DefaultBehaviorRules().SenseRadius, Weak: 5, Stages: [2]int64{10, 17}, sated: 30}
	if testPlayRules != want {
		t.Fatalf("default rules: %+v, want %+v", testPlayRules, want)
	}

	w, err := DefaultWorld(1, 32)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(w, Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, httptest.NewRequest("GET", "/game/rules", nil))
	var got playRules
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	s := DefaultWorldSettings()
	want = playRules{
		Bite: s.PersonBite, Upkeep: s.PersonUpkeep, StepCost: s.StepCost, Full: s.PersonFull,
		Night: s.Night, Strike: s.PersonStrike, Carry: s.Work.Carry, WallWood: s.Work.WallWood, DoorWood: s.Work.DoorWood, BedWood: s.Work.BedWood, BedStone: s.Work.BedStone, HearthWood: s.Work.HearthWood, HearthStone: s.Work.HearthStone, RawShare: s.RawShare, CookedShare: s.CookedShare, PlantGrowth: s.PlantGrowth, SeedCarry: s.Work.SeedCarry, FoodCarry: s.Work.FoodCarry, HarvestShare: s.Work.HarvestShare, ToolWood: s.Work.ToolWood, ToolStone: s.Work.ToolStone, ToolUses: s.Work.ToolUses, ToolFactor: s.Work.ToolFactor, TreeWood: s.TreeWood, StoneCarry: s.Work.StoneCarry, OutcropStone: s.OutcropStone,
		Health: s.PersonHealth, HealAt: s.HealAt, Sense: 3,
		Weak: s.HerbivoreNewborn, Stages: [2]int64{10 * EnergyScale, 17 * EnergyScale},
	}
	if res.Code != 200 || got != want {
		t.Fatalf("GET /game/rules: %d %+v, want %+v", res.Code, got, want)
	}
}

// withTrees restores w with n trees on cells that nothing holds.
func withTrees(t *testing.T, w *sim.World, n int) *sim.World {
	t.Helper()
	cp, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	held := map[sim.Position]bool{}
	for _, c := range cp.State.Creatures {
		held[c.Position] = true
	}
	for _, p := range cp.State.Plants {
		held[p.Position] = true
	}
	restored, err := sim.Restore(cp)
	if err != nil {
		t.Fatal(err)
	}
	// Every third free cell, so they are spread over the world.
	free := 0
	for y := range cp.Config.Height {
		for x := range cp.Config.Width {
			p := sim.Position{X: x, Y: y}
			if held[p] || n == 0 {
				continue
			}
			if free++; free%3 == 0 {
				restored.AddStructure(sim.Structure{Kind: sim.StructureTree, Position: p, Wood: 10})
				n--
			}
		}
	}
	if n > 0 {
		t.Fatalf("no room for %d more trees", n)
	}
	return restored
}

// client is what a browser keeps: every entity it was told about.
type client struct {
	creatures  map[sim.EntityID]cmpCreature
	plants     map[sim.EntityID]cmpPlant
	structures map[sim.EntityID]structureJSON
}

func (c *client) apply(e viewEventJSON) {
	if e.Full || c.creatures == nil {
		c.creatures, c.plants = map[sim.EntityID]cmpCreature{}, map[sim.EntityID]cmpPlant{}
		c.structures = map[sim.EntityID]structureJSON{}
	}
	for _, id := range e.Removed {
		delete(c.creatures, id)
		delete(c.plants, id)
		delete(c.structures, id)
	}
	for _, x := range e.Creatures {
		c.creatures[x.ID] = x.cmp()
	}
	for _, p := range e.Plants {
		c.plants[p.ID] = p.cmp()
	}
	for _, st := range e.Structures {
		c.structures[st.ID] = st
	}
}

// window is what should be in a window, worked out from the state alone,
// with the level of detail described in view.go. own is the player's
// creature, or zero.
func window(state sim.WorldState, center sim.Position, radius int32, own sim.EntityID) client {
	in := func(p sim.Position) bool {
		return p.X >= center.X-radius && p.X <= center.X+radius && p.Y >= center.Y-radius && p.Y <= center.Y+radius
	}
	nearOwn := func(p sim.Position) bool {
		return own != 0 && max(p.X-center.X, center.X-p.X, p.Y-center.Y, center.Y-p.Y) <= NearRadius
	}
	w := client{map[sim.EntityID]cmpCreature{}, map[sim.EntityID]cmpPlant{}, map[sim.EntityID]structureJSON{}}
	for id, st := range state.Structures {
		if radius < 0 || in(st.Position) {
			w.structures[id] = structureJSON{ID: id, Kind: st.Kind, X: st.Position.X, Y: st.Position.Y, Wood: st.Wood}
		}
	}
	for id, c := range state.Creatures {
		if c.IsAlive() && (radius < 0 || in(c.Position)) {
			x := cmpCreature{ID: id, Kind: c.Kind, X: c.Position.X, Y: c.Position.Y, Controller: c.Controller}
			if id == own {
				x.Energy, x.Exact, x.Wood = c.Energy, true, c.Wood
			} else {
				x.Weak = c.Energy < testPlayRules.Weak
			}
			if c.Kind == sim.KindPerson && c.Health != testPlayRules.Health {
				x.Health = c.Health
			}
			x.Hunting = c.Kind == sim.KindPredator && c.Energy < testPlayRules.sated
			w.creatures[id] = x
		}
	}
	for id, p := range state.Plants {
		if radius < 0 || in(p.Position) {
			x := cmpPlant{ID: id, X: p.Position.X, Y: p.Position.Y}
			if nearOwn(p.Position) {
				x.Energy, x.Exact = p.Energy, true
			} else {
				x.Stage, x.Staged = testPlayRules.plantStage(p.Energy), true
			}
			w.plants[id] = x
		}
	}
	return w
}

// A client applying change events always holds exactly the window, as the
// player's creature walks, creatures move, plants grow, things die and the
// player loses and regains a creature, including when the stream skips
// ticks as it does for a slow reader.
func TestChangeEventsRebuildTheWindow(t *testing.T) {
	w := withTrees(t, testWorld(t), 40)
	structuresSeen := 0
	const player = sim.PlayerID(1)
	v := newViewer(3, false)
	var c client
	var creature sim.EntityID
	var center sim.Position
	bytesFull, bytesDelta := 0, 0

	for tick := 0; tick < 150; tick++ {
		state := w.State()
		creature = 0
		for _, id := range state.CreatureIDs {
			if x := state.Creatures[id]; x.Controller == player && x.IsAlive() {
				creature, center = id, x.Position
			}
		}
		if tick == 0 {
			center = sim.Position{X: 12, Y: 12} // the viewer's default for a 24x24 world
		}

		// Skip some ticks entirely, as a stream that fell behind does.
		if tick%7 != 3 {
			tv := newTickView(testPlayRules, w.Config(), state, state.Hash())
			event := v.event(tv, creature)
			e := decodeViewEvent(t, event)
			if e.Tick != state.Tick || e.Full != (tick == 0) {
				t.Fatalf("tick %d: event for tick %d, full %v", tick, e.Tick, e.Full)
			}
			if e.View.X0 != center.X-3 || e.View.Y1 != center.Y+3 {
				t.Fatalf("tick %d: view %+v not centered on %v", tick, e.View, center)
			}
			c.apply(e)
			want := window(state, center, 3, creature)
			if !maps.Equal(c.structures, want.structures) {
				t.Fatalf("tick %d: client holds structures %v, window has %v", tick, c.structures, want.structures)
			}
			structuresSeen = max(structuresSeen, len(c.structures))
			if !maps.Equal(c.creatures, want.creatures) || !maps.Equal(c.plants, want.plants) {
				t.Fatalf("tick %d: client holds %d creatures and %d plants, window has %d and %d",
					tick, len(c.creatures), len(c.plants), len(want.creatures), len(want.plants))
			}
			full := newViewer(3, true).event(tv, creature)
			bytesFull += len(full)
			bytesDelta += len(event)
		}

		// Walk the player's creature west and east; join at the start and
		// again after it dies (a person starts with 30 energy).
		in := sim.TickInputs{}
		if creature == 0 {
			in.Joins = []sim.Join{{Player: player}}
		} else {
			to := sim.Position{X: center.X + 1, Y: center.Y}
			if (tick/10)%2 == 1 {
				to.X = center.X - 1
			}
			if to.InBounds(24, 24) {
				in.Move = []sim.PlayerMove{{Player: player, Intent: sim.MoveIntent{ActorID: creature, To: to}}}
			}
		}
		if _, _, err := w.StepRecorded(in); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("change events are %.0f%% of full windows (%d bytes against %d)", 100*float64(bytesDelta)/float64(bytesFull), bytesDelta, bytesFull)
	if structuresSeen == 0 {
		t.Fatal("no structure was ever in the window")
	}
	if bytesDelta >= bytesFull {
		t.Fatalf("change events (%d bytes) are not smaller than full windows (%d)", bytesDelta, bytesFull)
	}
}

func TestWholeWorldView(t *testing.T) {
	w := withTrees(t, testWorld(t), 20)
	state := w.State()
	e := decodeViewEvent(t, newViewer(-1, false).event(newTickView(testPlayRules, w.Config(), state, state.Hash()), 0))
	var c client
	c.apply(e)
	want := window(state, sim.Position{}, -1, 0)
	if !e.Full || e.View.X0 != 0 || e.View.X1 != 23 || !maps.Equal(c.creatures, want.creatures) || !maps.Equal(c.plants, want.plants) || len(c.structures) != 20 || !maps.Equal(c.structures, want.structures) {
		t.Fatalf("whole-world view: full %v view %+v, %d/%d creatures", e.Full, e.View, len(c.creatures), len(want.creatures))
	}
	if e.Hash != state.Hash().String() {
		t.Fatal("event hash is not the state hash")
	}
}

// Several plants can share a cell (nothing forbids it), and the index keeps
// them all.
func TestViewIndexKeepsSharedCells(t *testing.T) {
	w := testWorld(t)
	state := w.State()
	var plantID sim.EntityID
	for _, id := range state.PlantIDs {
		plantID = id
		break
	}
	p := state.Plants[plantID]
	twin := p
	twin.ID = state.NextEntity
	state.Plants[twin.ID] = twin
	state.PlantIDs = append(state.PlantIDs, twin.ID)
	tv := newTickView(testPlayRules, w.Config(), state, state.Hash())
	cell := cellOf(p.Position, 24)
	ids := map[sim.EntityID]bool{}
	for _, e := range tv.byCell[tv.cellStart[cell]:tv.cellStart[cell+1]] {
		ids[e.id] = true
	}
	if !ids[plantID] || !ids[twin.ID] {
		t.Fatalf("cell %v holds %v, want both %d and %d", p.Position, ids, plantID, twin.ID)
	}
}

// With FullUpdates every event is a whole window, not just the first.
func TestFullUpdatesSendWholeWindowEveryTick(t *testing.T) {
	w := testWorld(t)
	v := newViewer(4, true)
	for range 3 {
		state := w.State()
		e := decodeViewEvent(t, v.event(newTickView(testPlayRules, w.Config(), state, state.Hash()), 0))
		var c client
		c.apply(e)
		want := window(state, sim.Position{X: 12, Y: 12}, 4, 0)
		if !e.Full || !maps.Equal(c.creatures, want.creatures) || !maps.Equal(c.plants, want.plants) {
			t.Fatalf("tick %d: full %v, %d plants, want %d", state.Tick, e.Full, len(c.plants), len(want.plants))
		}
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
}
