package game

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// wetGround is groundWith with water in the given cells.
func wetGround(structures map[sim.Position]sim.StructureKind, wet ...sim.Position) ground {
	g := groundWith(nil, structures, nil)
	under := map[sim.Position]bool{}
	for _, p := range wet {
		under[p] = true
	}
	g.view.water = func(p sim.Position) bool { return under[p] }
	for _, p := range wet {
		g.view.solid[cellOf(p, g.view.width)] = true
	}
	return g
}

func TestStepGoesAlongABank(t *testing.T) {
	me := at(5, 5)
	for name, tt := range map[string]struct {
		wet    []sim.Position
		dx, dy int32
		want   sim.Position // me means stay
	}{
		"past a pond":           {[]sim.Position{at(6, 5)}, 1, 0, at(6, 4)},
		"along a slanting bank": {[]sim.Position{at(6, 5), at(6, 4)}, 1, 0, at(6, 6)},
		"not into a lake":       {[]sim.Position{at(6, 4), at(6, 5), at(6, 6)}, 1, 0, me},
		"not through a corner":  {[]sim.Position{at(6, 5), at(5, 4)}, 1, -1, me},
	} {
		got, ok := wetGround(nil, tt.wet...).step(me, tt.dx, tt.dy)
		if got != tt.want || ok != (tt.want != me) {
			t.Errorf("%s: step = %v, %v, want %v", name, got, ok, tt.want)
		}
	}
}

func TestNothingIsMadeOnWater(t *testing.T) {
	g := wetGround(nil, at(6, 5))
	for _, kind := range []string{pressBuild, pressDoor} {
		if _, b := g.work(at(5, 5), sim.Creature{Wood: 10}, pressRequest{Kind: kind, X: 6, Y: 5}); b != nil {
			t.Errorf("%s on water: %+v", kind, b)
		}
		if _, b := g.work(at(5, 5), sim.Creature{Wood: 10}, pressRequest{Kind: kind, X: 4, Y: 5}); b == nil {
			t.Errorf("%s on land: nothing", kind)
		}
	}
	if p := g.planting(at(5, 5), 3, pressRequest{Kind: pressPlant, X: 6, Y: 5}); p != nil {
		t.Errorf("planted on water at %v", p)
	}
}

// What clients are told about water and rock is what the engine uses.
func TestTerrainMatchesTheEngine(t *testing.T) {
	w, err := DefaultWorld(2, 64)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(w, Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, httptest.NewRequest("GET", "/game/terrain", nil))
	var got terrainJSON
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	under, lakes := sim.WaterAt(w.Config()), 0
	rocky, err := sim.Rock(w.Config(), DefaultWorldSettings().Fertility.Rock)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 64 * 64 {
		want := under(at(int32(i%64), int32(i/64)))
		if want {
			lakes++
		}
		if got.Water[i/8]>>(i%8)&1 == 1 != want || got.Rock[i/8]>>(i%8)&1 == 1 != rocky[i] {
			t.Fatalf("cell %d: wrong", i)
		}
	}
	if got.Width != 64 || got.Height != 64 || lakes == 0 {
		t.Errorf("%dx%d with %d cells of water", got.Width, got.Height, lakes)
	}
}
