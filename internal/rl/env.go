// Package rl turns a small world into a reinforcement learning environment:
// one agent controls one herbivore and is paid for every tick it stays alive.
//
// The agent acts through the same external inputs as a player, so it obeys
// every engine rule and an episode is a deterministic function of its seed and
// its actions. See docs/rl.md.
package rl

import (
	"errors"
	"fmt"
	"math"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Action is what the agent does in one tick.
type Action int

// ActionStay does nothing. Actions 1 to 8 step to a neighboring cell, in the
// order of moveOffsets. ActionEat bites the nearest plant in reach.
const (
	ActionStay Action = 0
	ActionEat  Action = 9
	NumActions        = 10
)

// moveOffsets holds the step of actions 1 to 8. Y grows downward.
var moveOffsets = [8][2]int32{
	{-1, -1}, {0, -1}, {1, -1},
	{-1, 0}, {1, 0},
	{-1, 1}, {0, 1}, {1, 1},
}

// agent is the player that controls the herbivore.
const agent sim.PlayerID = 1

var (
	// ErrNotRunning is returned by Step before the first Reset and after an
	// episode has ended.
	ErrNotRunning    = errors.New("no episode is running; call Reset")
	ErrInvalidAction = errors.New("invalid action")
)

// Config describes the environment. DefaultConfig is the first task.
type Config struct {
	Width, Height int32
	Plants        int   // plants at the start
	StartEnergy   int64 // the herbivore's energy at the start
	Upkeep        int64 // energy spent every tick, whatever the agent does
	MoveCost      int64 // extra energy spent on each move
	Bite          int64 // energy gained by eating once
	PlantEnergy   int64 // energy in each plant; plants do not grow
	PlantLifespan uint32
	Sprouts       int32 // cells tried for a new plant each tick
	ViewRadius    int32 // the agent sees a square this far in each direction
	MaxSteps      int   // an episode still running after this many is truncated
}

// DefaultConfig is a 16x16 world with no predators, where food is scarce enough
// that the agent has to look for it. The engine's default rules would not do:
// herbivores there have no upkeep, so standing still is a perfect score.
func DefaultConfig() Config {
	return Config{
		Width: 16, Height: 16,
		Plants:        12,
		StartEnergy:   30,
		Upkeep:        1,
		MoveCost:      1,
		Bite:          3,
		PlantEnergy:   9,
		PlantLifespan: 12,
		Sprouts:       1,
		ViewRadius:    3,
		MaxSteps:      500,
	}
}

// Validate checks what the engine does not check itself.
func (c Config) Validate() error {
	switch {
	case c.Width < 1 || c.Height < 1:
		return fmt.Errorf("world must be at least 1x1: %dx%d", c.Width, c.Height)
	case c.StartEnergy <= 0:
		return fmt.Errorf("start energy must be positive: %d", c.StartEnergy)
	case c.Upkeep <= 0:
		return fmt.Errorf("upkeep must be positive, or an idle agent never dies: %d", c.Upkeep)
	case c.PlantEnergy < c.Bite:
		return fmt.Errorf("plant energy %d is less than a bite of %d, so nothing can be eaten", c.PlantEnergy, c.Bite)
	case c.ViewRadius < 1 || c.ViewRadius > sim.MaxSenseRadius:
		return fmt.Errorf("view radius must be between 1 and %d: %d", sim.MaxSenseRadius, c.ViewRadius)
	case c.MaxSteps < 1:
		return fmt.Errorf("max steps must be positive: %d", c.MaxSteps)
	}
	return nil
}

func (c Config) newWorld(seed uint64) (*sim.World, error) {
	behavior := sim.DefaultBehaviorRules()
	behavior.HerbivoreBite = c.Bite
	// Reset's joining tick must not leave a second herbivore behind.
	behavior.HerbivoreReproduceAt = math.MaxInt64
	return sim.NewPopulatedWorld("rl", sim.WorldConfig{
		Width: c.Width, Height: c.Height,
		RegionWidth: c.Width, RegionHeight: c.Height,
		InitialPlants:     c.Plants,
		InitialHerbivores: 1,
		Seed:              seed,
	}, sim.InitialEnergy{Plant: c.PlantEnergy, Herbivore: c.StartEnergy},
		sim.WithBehavior(behavior),
		sim.WithRules(c.rules()))
}

func (c Config) rules() sim.Rules {
	return sim.Rules{
		Environment: sim.EnvironmentRules{SproutAttempts: c.Sprouts, SproutEnergy: c.PlantEnergy},
		Aging:       sim.AgingRules{Plant: c.PlantLifespan},
		Metabolism:  sim.MetabolismRules{Herbivore: c.Upkeep},
		Movement:    sim.MovementRules{EnergyCost: c.MoveCost},
		// Never used, because nothing reproduces, but the engine checks it.
		Reproduction: sim.DefaultRules().Reproduction,
	}
}

// ObservationSize is the length of every observation: two values per visible
// cell, then the agent's energy.
func (c Config) ObservationSize() int {
	side := int(2*c.ViewRadius + 1)
	return 2*side*side + 1
}

// StepResult is what one action led to.
type StepResult struct {
	Observation []float32
	Reward      float64
	Terminated  bool // the herbivore died
	Truncated   bool // the episode reached MaxSteps with the herbivore alive
}

// Env runs one episode at a time. It is not safe for concurrent use; run
// several Envs instead.
type Env struct {
	config  Config
	world   *sim.World
	state   sim.WorldState // the committed state the next action is chosen from
	self    sim.EntityID
	steps   int
	running bool
}

func NewEnv(config Config) (*Env, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &Env{config: config}, nil
}

// Reset starts a new episode and returns its first observation. The same seed
// always gives the same world.
//
// The agent takes over the herbivore by joining as a player does, which takes
// one tick. The herbivore acts on its own in that tick, and it is not counted
// as a step.
func (e *Env) Reset(seed uint64) ([]float32, error) {
	e.running = false
	world, err := e.config.newWorld(seed)
	if err != nil {
		return nil, err
	}
	report, err := world.StepWith(sim.TickInputs{Joins: []sim.Join{{Player: agent}}})
	if err != nil {
		return nil, err
	}
	if join := report.Joins[0]; !join.Accepted() {
		return nil, fmt.Errorf("join rejected: %s", join.Result)
	}
	self := report.Joins[0].Creature
	state := world.State()
	if _, alive := state.Creatures[self]; !alive {
		return nil, errors.New("the herbivore died before the first step; raise StartEnergy")
	}
	e.world, e.state, e.self = world, state, self
	e.steps, e.running = 0, true
	return e.observe(), nil
}

// Step runs one tick with the agent's action. The reward is 1 if the herbivore
// is alive after it and 0 if not. An action that cannot be carried out, such as
// walking off the edge or eating with nothing in reach, does nothing.
func (e *Env) Step(action Action) (StepResult, error) {
	if !e.running {
		return StepResult{}, ErrNotRunning
	}
	if action < 0 || action >= NumActions {
		return StepResult{}, fmt.Errorf("%w: %d", ErrInvalidAction, action)
	}
	if _, err := e.world.StepWith(e.inputs(action)); err != nil {
		return StepResult{}, err
	}
	e.state = e.world.State()
	e.steps++

	var result StepResult
	if _, alive := e.state.Creatures[e.self]; alive {
		result.Reward = 1
		result.Truncated = e.steps >= e.config.MaxSteps
	} else {
		result.Terminated = true
	}
	result.Observation = e.observe()
	e.running = !result.Terminated && !result.Truncated
	return result, nil
}

// StateHash identifies the world's exact state, to compare episodes. It is
// zero before the first Reset.
func (e *Env) StateHash() sim.StateHash {
	if e.world == nil {
		return sim.StateHash{}
	}
	return e.world.StateHash()
}

// View is the whole world, to draw it. The agent never sees this.
type View struct {
	Food   []float32 // each cell's food as a share of a full plant, row by row
	X, Y   int32     // the herbivore's cell
	Energy int64
	Alive  bool // if false, X, Y and Energy are zero
}

// View returns the running or just ended episode's current state.
func (e *Env) View() (View, error) {
	if e.world == nil {
		return View{}, ErrNotRunning
	}
	v := View{Food: make([]float32, int(e.config.Width)*int(e.config.Height))}
	for _, id := range e.state.PlantIDs {
		p := e.state.Plants[id]
		v.Food[int(p.Position.Y)*int(e.config.Width)+int(p.Position.X)] = float32(p.Energy) / float32(e.config.PlantEnergy)
	}
	if self, alive := e.state.Creatures[e.self]; alive {
		v.X, v.Y, v.Energy, v.Alive = self.Position.X, self.Position.Y, self.Energy, true
	}
	return v, nil
}

func (e *Env) inputs(action Action) sim.TickInputs {
	at := e.state.Creatures[e.self].Position
	switch action {
	case ActionStay:
		return sim.TickInputs{}
	case ActionEat:
		target, ok := e.nearestFood(at)
		if !ok {
			return sim.TickInputs{}
		}
		return sim.TickInputs{Feed: []sim.PlayerFeed{{Player: agent, Intent: sim.FeedIntent{
			ActorID: e.self, TargetID: target, Amount: e.config.Bite,
		}}}}
	default:
		o := moveOffsets[action-1]
		return sim.TickInputs{Move: []sim.PlayerMove{{Player: agent, Intent: sim.MoveIntent{
			ActorID: e.self, To: sim.Position{X: at.X + o[0], Y: at.Y + o[1]},
		}}}}
	}
}

// nearestFood returns the nearest plant in reach that holds a full bite. Ties
// go to the first in PlantIDs, which is part of the state, so the choice is
// deterministic.
func (e *Env) nearestFood(at sim.Position) (sim.EntityID, bool) {
	best, found := sim.EntityID(0), int32(2)
	for _, id := range e.state.PlantIDs {
		p := e.state.Plants[id]
		d := max(p.Position.X-at.X, at.X-p.Position.X, p.Position.Y-at.Y, at.Y-p.Position.Y)
		if d < found && p.Energy >= e.config.Bite {
			best, found = id, d
		}
	}
	return best, found < 2
}

// observe encodes what the agent sees, every value in [0, 1]:
//
//   - food in each visible cell, row by row from the top left, as a share of a
//     full plant;
//   - then 1 for each visible cell outside the world and 0 for the rest;
//   - then the agent's own energy, where 1 means twice StartEnergy or more.
//
// The agent is always in the middle cell. A dead agent sees all zeros.
func (e *Env) observe() []float32 {
	obs := make([]float32, e.config.ObservationSize())
	self, alive := e.state.Creatures[e.self]
	if !alive {
		return obs
	}
	r := e.config.ViewRadius
	side := 2*r + 1
	cells := int(side * side)

	for _, id := range e.state.PlantIDs {
		p := e.state.Plants[id]
		x, y := p.Position.X-self.Position.X+r, p.Position.Y-self.Position.Y+r
		if x >= 0 && x < side && y >= 0 && y < side {
			obs[y*side+x] = float32(p.Energy) / float32(e.config.PlantEnergy)
		}
	}
	for y := range side {
		for x := range side {
			p := sim.Position{X: self.Position.X + x - r, Y: self.Position.Y + y - r}
			if !p.InBounds(e.config.Width, e.config.Height) {
				obs[cells+int(y*side+x)] = 1
			}
		}
	}
	obs[2*cells] = min(1, float32(self.Energy)/float32(2*e.config.StartEnergy))
	return obs
}
