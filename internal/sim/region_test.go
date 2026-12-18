package sim

import (
	"reflect"
	"strings"
	"testing"
)

// regionSizes cover one-cell regions (every neighbor is across a border),
// sizes that do not divide the 48-cell test world, strips, a region the size
// of the world, and one larger than it.
var regionSizes = [][2]int32{{1, 1}, {7, 5}, {13, 13}, {16, 48}, {48, 3}, {48, 48}, {1000, 1000}}

// regionIntents generates every region's intents for the snapshot with the
// given halo and merges them. checked uses GenerateRegion; otherwise
// generateRegion runs, which skips the halo check, so a halo that is too
// narrow can be tried.
func regionIntents(t *testing.T, config WorldConfig, rules BehaviorRules, snapshot WorldState,
	regions []Region, halo int32, checked bool) Intents {
	t.Helper()
	inputs, err := NewRegionInputs(config, snapshot, regions, halo)
	if err != nil {
		t.Fatal(err)
	}
	parts := make([]Intents, len(regions))
	for i, in := range inputs {
		r := in.Region
		generate := GenerateRegion
		if !checked {
			generate = generateRegion
		}
		if parts[i], err = generate(config, rules, in); err != nil {
			t.Fatalf("region %d: %v", r.ID, err)
		}
	}
	return mergeIntents(parts)
}

func TestRegionIntentsMatchSequential(t *testing.T) {
	seeds, ticks := []uint64{1, 2, 3, 4}, 150
	if testing.Short() {
		seeds, ticks = seeds[:1], 30
	}
	wide := DefaultBehaviorRules()
	wide.SenseRadius, wide.FleeRadius = 6, 4
	// The wider sense radius checks that the halo follows the rules; one seed
	// is enough for that.
	// Spacing reads two cells away, so with a sense radius of 1 it, not the
	// senses, sets the halo.
	spaced, near := DefaultBehaviorRules(), DefaultBehaviorRules()
	spaced.HerbivoreSpacing = 3
	near.SenseRadius, near.FleeRadius, near.PersonFleeRadius, near.HerbivoreSpacing = 1, 1, 1, 2
	for _, rules := range []BehaviorRules{DefaultBehaviorRules(), wide, spaced, near, herdRules(), nightRules()} {
		sequential, err := NewBehaviorGenerator(rules)
		if err != nil {
			t.Fatal(err)
		}
		seeds := seeds
		if rules != DefaultBehaviorRules() {
			seeds = seeds[:1]
		}
		for _, seed := range seeds {
			w := hashedWorld(t, 48, seed)
			w.generate = sequential
			config := w.Config()
			layouts := make([][]Region, len(regionSizes))
			for i, size := range regionSizes {
				if layouts[i], err = GridRegions(config.Width, config.Height, size[0], size[1]); err != nil {
					t.Fatal(err)
				}
			}
			for tick := 0; tick <= ticks; tick++ {
				snapshot := w.State()
				want, err := sequential(config, snapshot)
				if err != nil {
					t.Fatal(err)
				}
				for i, regions := range layouts {
					// One-cell regions cost about 20 times the others, and
					// far more with the wide halo; one seed of the default
					// rules is enough for them.
					if regionSizes[i] == [2]int32{1, 1} && (seed != seeds[0] || rules != DefaultBehaviorRules()) {
						continue
					}
					got := regionIntents(t, config, rules, snapshot, regions, HaloWidth(rules), true)
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("sense %d seed %d tick %d regions %v: intents differ from sequential\ngot  %+v\nwant %+v",
							rules.SenseRadius, seed, tick, regionSizes[i], got, want)
					}
				}
				if err := w.Step(); err != nil {
					t.Fatalf("seed %d tick %d: %v", seed, tick, err)
				}
			}
		}
	}
}

// A halo one cell narrower than HaloWidth must change some intents, which
// shows HaloWidth is the real bound and not just a safe overestimate. The
// checked GenerateRegion refuses such an input.
func TestRegionIntentsDivergeWithNarrowHalo(t *testing.T) {
	near := DefaultBehaviorRules()
	near.SenseRadius, near.FleeRadius, near.PersonFleeRadius, near.HerbivoreSpacing = 1, 1, 1, 2
	t.Run("default", func(t *testing.T) { testNarrowHaloDiverges(t, DefaultBehaviorRules()) })
	t.Run("spacing", func(t *testing.T) { testNarrowHaloDiverges(t, near) })
	alarm := DefaultBehaviorRules()
	alarm.HerbivoreAlarmRadius = 3
	t.Run("alarm", func(t *testing.T) { testNarrowHaloDiverges(t, alarm) })
	// Prey is dense here, so the nearest is rarely far.
	night := nightRules()
	night.SenseRadius, night.FleeRadius, night.PersonFleeRadius, night.Night.PredatorSense = 1, 1, 1, 2
	t.Run("night", func(t *testing.T) { testNarrowHaloDiverges(t, night) })
	escape := DefaultBehaviorRules()
	escape.SenseRadius, escape.FleeRadius, escape.PersonFleeRadius, escape.HerbivoreEscapeSteps = 2, 2, 2, 3
	t.Run("escape", func(t *testing.T) { testNarrowHaloDiverges(t, escape) })
	follow := DefaultBehaviorRules()
	follow.SenseRadius, follow.FleeRadius, follow.PersonFleeRadius, follow.PredatorSatedAt = 1, 1, 1, 1
	follow.Stroll = StrollRules{Bout: 4, Walk: 100, StepEvery: 1, Follow: 3}
	t.Run("stroll", func(t *testing.T) { testNarrowHaloDiverges(t, follow) })
}

func testNarrowHaloDiverges(t *testing.T, rules BehaviorRules) {
	t.Helper()
	sequential, err := NewBehaviorGenerator(rules)
	if err != nil {
		t.Fatal(err)
	}
	w := hashedWorld(t, 48, 1)
	config := w.Config()
	regions, err := GridRegions(config.Width, config.Height, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	narrow := HaloWidth(rules) - 1

	in, err := NewRegionInput(config, w.State(), regions[0], narrow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := GenerateRegion(config, rules, in); err == nil || !strings.Contains(err.Error(), "halo") {
		t.Fatalf("GenerateRegion with halo %d: got %v, want a halo error", narrow, err)
	}

	for tick := 0; tick < 50; tick++ {
		snapshot := w.State()
		want, err := sequential(config, snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if got := regionIntents(t, config, rules, snapshot, regions, narrow, false); !reflect.DeepEqual(got, want) {
			return
		}
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatalf("a halo of %d matched the sequential intents for 50 ticks; HaloWidth %d is not tight",
		narrow, HaloWidth(rules))
}

func TestRegionIntentsForEmptyWorld(t *testing.T) {
	config := stepConfig()
	snapshot := NewWorld("empty", config).State()
	regions, err := GridRegions(config.Width, config.Height, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	rules := DefaultBehaviorRules()
	if got := regionIntents(t, config, rules, snapshot, regions, HaloWidth(rules), true); !reflect.DeepEqual(got, Intents{}) {
		t.Fatalf("got %+v from an empty world, want none", got)
	}
}

func TestGridRegionsPartitionTheWorld(t *testing.T) {
	const width, height = 48, 30
	for _, size := range regionSizes {
		regions, err := GridRegions(width, height, size[0], size[1])
		if err != nil {
			t.Fatal(err)
		}
		owner := make(map[Position]RegionID)
		for i, r := range regions {
			if r.ID != RegionID(i) {
				t.Fatalf("%v: region %d has ID %d", size, i, r.ID)
			}
			if r.Bounds.empty() || !worldRect(WorldConfig{Width: width, Height: height}).ContainsRect(r.Bounds) {
				t.Fatalf("%v: region %d bounds %+v are empty or outside the world", size, i, r.Bounds)
			}
			for y := r.Bounds.MinY; y < r.Bounds.MaxY; y++ {
				for x := r.Bounds.MinX; x < r.Bounds.MaxX; x++ {
					p := Position{X: x, Y: y}
					if prev, dup := owner[p]; dup {
						t.Fatalf("%v: cell %+v is in regions %d and %d", size, p, prev, r.ID)
					}
					owner[p] = r.ID
				}
			}
		}
		if len(owner) != width*height {
			t.Fatalf("%v: regions cover %d of %d cells", size, len(owner), width*height)
		}
		// Row-major: the first region is at the origin, and IDs increase
		// along X before Y.
		if regions[0].Bounds.MinX != 0 || regions[0].Bounds.MinY != 0 {
			t.Fatalf("%v: first region %+v is not at the origin", size, regions[0].Bounds)
		}
		if len(regions) > 1 && size[0] < width && regions[1].Bounds.MinY != 0 {
			t.Fatalf("%v: second region %+v is not next along X", size, regions[1].Bounds)
		}
	}

	for _, bad := range [][4]int32{{0, 10, 1, 1}, {10, -1, 1, 1}, {10, 10, 0, 1}, {10, 10, 1, -2}} {
		if _, err := GridRegions(bad[0], bad[1], bad[2], bad[3]); err == nil {
			t.Fatalf("GridRegions%v: want an error", bad)
		}
	}
}

func TestNewRegionInputRejectsBadRegions(t *testing.T) {
	config := stepConfig()
	snapshot := NewWorld("w", config).State()
	for _, r := range []Rect{
		{MinX: 0, MinY: 0, MaxX: 0, MaxY: 1},
		{MinX: -1, MinY: 0, MaxX: 1, MaxY: 1},
		{MinX: 0, MinY: 0, MaxX: config.Width + 1, MaxY: 1},
	} {
		if _, err := NewRegionInput(config, snapshot, Region{Bounds: r}, 1); err == nil {
			t.Fatalf("region %+v: want an error", r)
		}
	}
	if _, err := NewRegionInput(config, snapshot, Region{Bounds: worldRect(config)}, -1); err == nil {
		t.Fatal("negative halo: want an error")
	}
}

// A worker receives its input from another process, so a malformed one must
// be an error, not a panic or a quietly different result.
func TestGenerateRegionRejectsMalformedInput(t *testing.T) {
	config := stepConfig()
	rules := DefaultBehaviorRules()
	world := worldRect(config)
	valid := func() RegionInput {
		return RegionInput{
			Region: Region{Bounds: Rect{MinX: 1, MinY: 1, MaxX: 3, MaxY: 3}},
			Window: world,
			Creatures: []Creature{
				{ID: 1, Kind: KindHerbivore, Position: Position{X: 1, Y: 1}, Energy: 10, Health: 1},
				{ID: 2, Kind: KindPredator, Position: Position{X: 4, Y: 4}, Energy: 10, Health: 1},
			},
			Plants: []Plant{{ID: 3, Position: Position{X: 2, Y: 1}, Energy: 5, Health: 1}},
		}
	}
	if _, err := GenerateRegion(config, rules, valid()); err != nil {
		t.Fatalf("valid input: %v", err)
	}

	cases := map[string]func(*RegionInput){
		"empty region":           func(in *RegionInput) { in.Region.Bounds.MaxX = in.Region.Bounds.MinX },
		"region outside window":  func(in *RegionInput) { in.Window = Rect{MaxX: 2, MaxY: 2} },
		"window outside world":   func(in *RegionInput) { in.Window.MaxX++ },
		"halo too narrow":        func(in *RegionInput) { in.Window = Rect{MaxX: 5, MaxY: 5} },
		"creature ID 0":          func(in *RegionInput) { in.Creatures[0].ID = 0 },
		"duplicate creature":     func(in *RegionInput) { in.Creatures[1].ID = 1 },
		"plant reuses an ID":     func(in *RegionInput) { in.Plants[0].ID = 2 },
		"dead creature":          func(in *RegionInput) { in.Creatures[0].Health = 0 },
		"depleted plant":         func(in *RegionInput) { in.Plants[0].Health = 0 },
		"creature outside":       func(in *RegionInput) { in.Creatures[1].Position = Position{X: -1, Y: 0} },
		"plant outside":          func(in *RegionInput) { in.Plants[0].Position = Position{X: 0, Y: config.Height} },
		"creatures share a cell": func(in *RegionInput) { in.Creatures[1].Position = in.Creatures[0].Position },
	}
	for name, mutate := range cases {
		in := valid()
		mutate(&in)
		if _, err := GenerateRegion(config, rules, in); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}

	bad := rules
	bad.SenseRadius = 0
	if _, err := GenerateRegion(config, bad, valid()); err == nil {
		t.Error("invalid rules: want an error")
	}
}
