package sim

import "testing"

// nightRules have short days, so that tests see both halves.
func nightRules() BehaviorRules {
	rules := DefaultBehaviorRules()
	rules.Night = NightRules{Cycle: 8, Length: 4, PredatorSense: 6}
	return rules
}

func TestNightIsTheEndOfEachCycle(t *testing.T) {
	n := NightRules{Cycle: 10, Length: 3, PredatorSense: 5}
	for tick, want := range map[Tick]bool{0: false, 6: false, 7: true, 9: true, 10: false, 16: false, 17: true, 1<<64 - 1: false} {
		if got := n.Dark(tick); got != want {
			t.Errorf("tick %d: dark = %v, want %v", tick, got, want)
		}
	}
	if (NightRules{}).Dark(9) {
		t.Error("it got dark without nights")
	}
}

// What a predator at (2,5) goes for, by day and by night.
func TestPredatorsHuntBySightInTheDayAndScentAtNight(t *testing.T) {
	const hungry, fed = 20, 40
	const day, night = 0, 4
	me := pos(2, 5)
	for name, tt := range map[string]struct {
		rules  BehaviorRules
		tick   Tick
		energy int64
		prey   Creature
		walls  []Position
		hunts  bool
	}{
		"day, near":                   {nightRules(), day, hungry, person(2, pos(5, 5), 30, 3), nil, true},
		"day, far":                    {nightRules(), day, hungry, person(2, pos(6, 5), 30, 3), nil, false},
		"day, fed":                    {nightRules(), day, fed, person(2, pos(4, 5), 30, 3), nil, false},
		"day, behind a wall":          {nightRules(), day, hungry, person(2, pos(5, 5), 30, 3), []Position{pos(4, 5)}, false},
		"day, herbivore behind one":   {nightRules(), day, hungry, herbivore(2, pos(5, 5), 30), []Position{pos(4, 5)}, false},
		"day, beside a wall":          {nightRules(), day, hungry, person(2, pos(5, 5), 30, 3), []Position{pos(4, 4)}, true},
		"day, past a closed corner":   {nightRules(), day, hungry, person(2, pos(5, 8), 30, 3), []Position{pos(4, 6), pos(3, 7)}, false},
		"night, far":                  {nightRules(), night, hungry, person(2, pos(8, 5), 30, 3), nil, true},
		"night, too far":              {nightRules(), night, hungry, person(2, pos(9, 5), 30, 3), nil, false},
		"night, fed":                  {nightRules(), night, fed, person(2, pos(8, 5), 30, 3), nil, true},
		"night, fed, only herbivores": {nightRules(), night, fed, herbivore(2, pos(4, 5), 30), nil, false},
		"night, behind a wall":        {nightRules(), night, hungry, person(2, pos(5, 5), 30, 3), []Position{pos(4, 5)}, true},
		"no nights, behind a wall":    {DefaultBehaviorRules(), night, hungry, person(2, pos(5, 5), 30, 3), []Position{pos(4, 5)}, true},
	} {
		state := feedingState([]Creature{predator(1, me, tt.energy), tt.prey}, nil)
		state.Tick = tt.tick
		for i, p := range tt.walls {
			id := EntityID(10 + i)
			state.Structures[id] = Structure{ID: id, Kind: StructureWall, Position: p, Wood: 2}
			state.StructureIDs = append(state.StructureIDs, id)
		}
		// Wandering is random, so hunting is getting closer on every seed.
		hunts := true
		for seed := uint64(1); seed <= 20; seed++ {
			config := behaviorConfig()
			config.Seed = seed
			moves := movesOf(generateForTest(t, config, state, tt.rules), 1)
			if len(moves) != 1 || chebyshevDistance(moves[0].To, tt.prey.Position) >= chebyshevDistance(me, tt.prey.Position) {
				hunts = false
			}
		}
		if hunts != tt.hunts {
			t.Errorf("%s: hunts = %v, want %v", name, hunts, tt.hunts)
		}
	}
}

// Sight does not depend on who looks at whom along the axes and diagonals,
// and nothing hides neighbors but a closed corner.
func TestSight(t *testing.T) {
	config := behaviorConfig()
	state := feedingState(nil, nil)
	for i, p := range []Position{pos(5, 4), pos(4, 5)} {
		id := EntityID(10 + i)
		state.Structures[id] = Structure{ID: id, Kind: StructureTree, Position: p, Wood: 2}
		state.StructureIDs = append(state.StructureIDs, id)
	}
	b := newBehavior(config, state, nightRules())
	for _, tt := range []struct {
		a, b Position
		want bool
	}{
		{pos(5, 5), pos(5, 5), true},
		{pos(5, 5), pos(6, 6), true},
		{pos(5, 5), pos(4, 4), false}, // the corner is closed
		{pos(5, 5), pos(6, 4), true},  // half of one is not
		{pos(5, 5), pos(5, 3), false},
		{pos(5, 5), pos(5, 8), true},
		{pos(6, 6), pos(3, 3), false},
		{pos(6, 3), pos(3, 3), true},
	} {
		if got, back := b.sees(tt.a, tt.b), b.sees(tt.b, tt.a); got != tt.want || back != tt.want {
			t.Errorf("%v and %v see each other: %v, %v, want %v", tt.a, tt.b, got, back, tt.want)
		}
	}
}
