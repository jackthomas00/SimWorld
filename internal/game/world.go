package game

import (
	"fmt"

	"github.com/jackthomas00/simworld/internal/sim"
)

// DefaultWorld is the default ecosystem on a size x size grid, with the
// populations of sim.DefaultExperiment scaled to the area. It is the world
// cmd/simworld-game serves and cmd/simworld-bots tests against.
func DefaultWorld(seed uint64, size int32) (*sim.World, error) {
	e := sim.DefaultExperiment()
	config := e.Config
	scale := func(n int) int { return n * int(size) * int(size) / int(config.Width*config.Height) }
	config.InitialPlants = scale(config.InitialPlants)
	config.InitialHerbivores = scale(config.InitialHerbivores)
	config.InitialPredators = scale(config.InitialPredators)
	config.Width, config.Height, config.RegionWidth, config.RegionHeight = size, size, size, size
	config.Seed = seed
	return sim.NewPopulatedWorld(fmt.Sprintf("game-seed-%d", seed), config, e.Initial, sim.WithRules(e.Rules), sim.WithBehavior(e.Behavior))
}
