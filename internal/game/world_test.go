package game

import (
	"path/filepath"
	"testing"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/distrib"
	"github.com/jackthomas00/simworld/internal/sim"
)

// The game turns on rules the engine's own tests leave off by default, so
// this runs the world it serves in every execution mode, each restored from a
// checkpoint file, and compares every tick's hash with a sequential run.
func TestDefaultWorldIsDeterministicInEveryMode(t *testing.T) {
	ticks := 200
	if testing.Short() {
		ticks = 40
	}
	sequential, err := DefaultWorld(3, 48)
	if err != nil {
		t.Fatal(err)
	}
	for range 50 {
		if err := sequential.Step(); err != nil {
			t.Fatal(err)
		}
	}
	cp, err := sequential.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "world.json")
	if err := checkpoint.Save(path, cp); err != nil {
		t.Fatal(err)
	}
	co, err := distrib.New(distrib.Options{
		WorldID: "game", RegionWidth: 7, RegionHeight: 5,
		Executors: []distrib.Executor{distrib.LocalExecutor{}, distrib.LocalExecutor{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string][]sim.WorldOption{
		"sequential":  nil,
		"parallel":    {sim.WithParallelism(sim.Parallelism{Workers: 4, TileSize: 8})},
		"distributed": {sim.WithBehaviorExecutor(co.Generate)},
	}
	worlds := map[string]*sim.World{}
	for name, opts := range modes {
		loaded, err := checkpoint.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if worlds[name], err = sim.Restore(loaded, opts...); err != nil {
			t.Fatal(err)
		}
	}
	for range ticks {
		if err := sequential.Step(); err != nil {
			t.Fatal(err)
		}
		want := sequential.StateHash()
		for name, w := range worlds {
			if err := w.Step(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if w.StateHash() != want {
				t.Fatalf("%s diverged at tick %d", name, w.Tick())
			}
		}
	}
}

// TestPlayerPace pins how long a player lasts without eating: one energy a
// tick sitting still, twice that walking, and never dying of old age.
func TestPlayerPace(t *testing.T) {
	// lifetime plays the only creature in an otherwise empty world, for at
	// most limit ticks, and returns its energy when the player got it and
	// the number of ticks it then lived.
	lifetime := func(s WorldSettings, walk bool, limit int) (energy int64, lived int) {
		t.Helper()
		s.Herbivores, s.Predators, s.HerbivoreFloor, s.PredatorFloor = 1, 0, 0, 0
		w, err := NewWorld(1, 32, s)
		if err != nil {
			t.Fatal(err)
		}
		const player = sim.PlayerID(1)
		if _, err := w.StepWith(sim.TickInputs{Joins: []sim.Join{{Player: player}}}); err != nil {
			t.Fatal(err)
		}
		for lived = 0; lived < limit; lived++ {
			var me sim.Creature
			for _, c := range w.State().Creatures {
				if c.Controller == player {
					me = c
				}
			}
			if !me.IsAlive() {
				return energy, lived
			}
			if lived == 0 {
				energy = me.Energy
			}
			var in sim.TickInputs
			if walk {
				to := me.Position
				to.X ^= 1 // back and forth between two cells
				in.Move = []sim.PlayerMove{{Player: player, Intent: sim.MoveIntent{ActorID: me.ID, To: to}}}
			}
			if _, err := w.StepWith(in); err != nil {
				t.Fatal(err)
			}
		}
		return energy, lived
	}

	s := DefaultWorldSettings()
	if energy, lived := lifetime(s, false, 2000); lived != int(energy) {
		t.Errorf("sitting still, %d energy lasted %d ticks, want %d", energy, lived, energy)
	}
	if energy, lived := lifetime(s, true, 2000); lived != int(energy+1)/2 {
		t.Errorf("walking, %d energy lasted %d ticks, want %d", energy, lived, (energy+1)/2)
	}
	s.HerbivoreUpkeep = 0
	if _, lived := lifetime(s, false, 1000); lived != 1000 {
		t.Errorf("with no upkeep a player died after %d ticks; AI herbivores die of age at 400", lived)
	}
}
