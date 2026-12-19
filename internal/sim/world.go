package sim

import "sync"

type EntityID uint64
type RegionID uint32
type Tick uint64

type Position struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
}

func (p Position) InBounds(width, height int32) bool {
	return p.X >= 0 && p.X < width && p.Y >= 0 && p.Y < height
}

type WorldConfig struct {
	Width             int32  `json:"width"`
	Height            int32  `json:"height"`
	RegionWidth       int32  `json:"region_width"`
	RegionHeight      int32  `json:"region_height"`
	InitialPlants     int    `json:"initial_plants"`
	InitialHerbivores int    `json:"initial_herbivores"`
	InitialPredators  int    `json:"initial_predators"`
	Seed              uint64 `json:"seed"`
	// Water is the world's lakes and rivers. The zero value is dry land.
	Water WaterRules `json:"water"`
}

type WorldState struct {
	Tick Tick

	CreatureIDs []EntityID
	Creatures   map[EntityID]Creature
	PlantIDs    []EntityID
	Plants      map[EntityID]Plant
	// Structures are trees and walls.
	StructureIDs []EntityID
	Structures   map[EntityID]Structure

	NextEntity EntityID
}

type World struct {
	mu       sync.RWMutex
	id       string
	config   WorldConfig
	rules    Rules
	generate IntentGenerator
	state    WorldState

	// behavior is set when generate comes from WithBehavior, and custom when
	// it comes from WithIntentGenerator. Checkpoint needs to know which.
	behavior *BehaviorRules
	custom   bool
	// parallelism configures the WithBehavior generator. It never changes
	// results, so checkpoints leave it out.
	parallelism Parallelism
	// executor, when set, replaces the WithBehavior generator. Like
	// parallelism it is an execution setting that checkpoints leave out.
	executor BehaviorExecutor
}

// WorldOption customizes a World at construction.
type WorldOption func(*World)

// WithRules replaces DefaultRules.
func WithRules(rules Rules) WorldOption {
	return func(w *World) { w.rules = rules }
}

// WithIntentGenerator sets the intent generator Step uses. Without one, every
// tick runs with no intents. A world with a custom generator cannot be
// checkpointed; use WithBehavior for worlds that must be.
func WithIntentGenerator(generate IntentGenerator) WorldOption {
	return func(w *World) {
		w.generate = generate
		w.behavior, w.custom = nil, false
		if generate != nil {
			w.custom = true
		}
	}
}

// WithBehavior drives creatures with NewParallelBehaviorGenerator(rules, p),
// where p comes from WithParallelism and is sequential by default. Invalid
// rules or parallelism make every Step fail during intent generation, like
// other rules, which are validated when their phase runs.
func WithBehavior(rules BehaviorRules) WorldOption {
	return func(w *World) {
		w.generate = nil // built by NewWorld once every option has applied
		w.behavior, w.custom = &rules, false
	}
}

// WithParallelism spreads the WithBehavior generator's work over goroutines.
// Results are identical for every setting. It has no effect on a world
// without WithBehavior, and may come before or after it.
func WithParallelism(p Parallelism) WorldOption {
	return func(w *World) { w.parallelism = p }
}

// BehaviorExecutor generates the intents of the WithBehavior rules for one
// tick from the snapshot S_t, somewhere other than the built-in generator: in
// regions, on other goroutines or in other processes (internal/distrib). Its
// intents must be exactly the built-in generator's, which the engine does not
// check; an executor that cannot produce them must return an error, and the
// tick then fails with the committed state unchanged.
type BehaviorExecutor func(config WorldConfig, rules BehaviorRules, snapshot WorldState) (Intents, error)

// WithBehaviorExecutor makes a WithBehavior world generate its intents with e
// instead of the built-in generator. It is an execution setting, like
// WithParallelism: results are unchanged, so it is not part of the config,
// the state hash or checkpoints, and a world that uses it can still be
// checkpointed. Pass it again to Restore to keep using it. It has no effect
// on a world without WithBehavior, and replaces WithParallelism on one with.
func WithBehaviorExecutor(e BehaviorExecutor) WorldOption {
	return func(w *World) { w.executor = e }
}

// Parallelism returns the world's intent generation setting.
func (w *World) Parallelism() Parallelism {
	return w.parallelism
}

func NewWorld(id string, config WorldConfig, opts ...WorldOption) *World {
	w := &World{
		id:       id,
		config:   config,
		rules:    DefaultRules(),
		generate: NoIntents,
		state: WorldState{
			Creatures:  make(map[EntityID]Creature),
			Plants:     make(map[EntityID]Plant),
			Structures: make(map[EntityID]Structure),
			NextEntity: 1,
		},
	}
	for _, opt := range opts {
		opt(w)
	}
	if w.behavior != nil {
		var generate IntentGenerator
		var err error
		if w.executor != nil {
			rules, execute := *w.behavior, w.executor
			if err = rules.Validate(); err == nil {
				generate = func(config WorldConfig, snapshot WorldState) (Intents, error) {
					return execute(config, rules, snapshot)
				}
			}
		} else {
			generate, err = NewParallelBehaviorGenerator(*w.behavior, w.parallelism)
		}
		if err != nil {
			generate = func(WorldConfig, WorldState) (Intents, error) { return Intents{}, err }
		}
		w.generate = generate
	}
	return w
}

func (w *World) ID() string {
	w.mu.RLock()
	defer w.mu.RUnlock()

	return w.id
}

func (w *World) Config() WorldConfig {
	w.mu.RLock()
	defer w.mu.RUnlock()

	return w.config
}

func (w *World) State() WorldState {
	w.mu.RLock()
	defer w.mu.RUnlock()

	return w.state.clone()
}

func (w *World) Tick() Tick {
	w.mu.RLock()
	defer w.mu.RUnlock()

	return w.state.Tick
}

func (w *World) AddCreature(creature Creature) EntityID {
	w.mu.Lock()
	defer w.mu.Unlock()

	if creature.ID == 0 {
		creature.ID = w.nextEntityID()
	} else if creature.ID >= w.state.NextEntity {
		w.state.NextEntity = creature.ID + 1
	}

	w.ensureEntityStores()
	if _, exists := w.state.Creatures[creature.ID]; !exists {
		w.state.CreatureIDs = append(w.state.CreatureIDs, creature.ID)
	}
	w.state.Creatures[creature.ID] = creature
	return creature.ID
}

func (w *World) AddPlant(plant Plant) EntityID {
	w.mu.Lock()
	defer w.mu.Unlock()

	if plant.ID == 0 {
		plant.ID = w.nextEntityID()
	} else if plant.ID >= w.state.NextEntity {
		w.state.NextEntity = plant.ID + 1
	}

	w.ensureEntityStores()
	if _, exists := w.state.Plants[plant.ID]; !exists {
		w.state.PlantIDs = append(w.state.PlantIDs, plant.ID)
	}
	w.state.Plants[plant.ID] = plant
	return plant.ID
}

// AddStructure adds a structure, assigning an ID if it has none. Like
// AddCreature it does not validate: an invalid structure makes the next tick
// fail at commit.
func (w *World) AddStructure(structure Structure) EntityID {
	w.mu.Lock()
	defer w.mu.Unlock()

	if structure.ID == 0 {
		structure.ID = w.nextEntityID()
	} else if structure.ID >= w.state.NextEntity {
		w.state.NextEntity = structure.ID + 1
	}

	w.ensureEntityStores()
	if _, exists := w.state.Structures[structure.ID]; !exists {
		w.state.StructureIDs = append(w.state.StructureIDs, structure.ID)
	}
	w.state.Structures[structure.ID] = structure
	return structure.ID
}

func (w *World) Creature(id EntityID) (Creature, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	creature, exists := w.state.Creatures[id]
	return creature, exists
}

func (w *World) Plant(id EntityID) (Plant, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	plant, exists := w.state.Plants[id]
	return plant, exists
}

func (w *World) Structure(id EntityID) (Structure, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	structure, exists := w.state.Structures[id]
	return structure, exists
}

func (w *World) CreatureList() []Creature {
	w.mu.RLock()
	defer w.mu.RUnlock()

	creatures := make([]Creature, 0, len(w.state.CreatureIDs))
	for _, id := range w.state.CreatureIDs {
		creature, exists := w.state.Creatures[id]
		if exists {
			creatures = append(creatures, creature)
		}
	}
	return creatures
}

func (w *World) PlantList() []Plant {
	w.mu.RLock()
	defer w.mu.RUnlock()

	plants := make([]Plant, 0, len(w.state.PlantIDs))
	for _, id := range w.state.PlantIDs {
		plant, exists := w.state.Plants[id]
		if exists {
			plants = append(plants, plant)
		}
	}
	return plants
}

func (w *World) StructureList() []Structure {
	w.mu.RLock()
	defer w.mu.RUnlock()

	structures := make([]Structure, 0, len(w.state.StructureIDs))
	for _, id := range w.state.StructureIDs {
		structure, exists := w.state.Structures[id]
		if exists {
			structures = append(structures, structure)
		}
	}
	return structures
}

func (w *World) nextEntityID() EntityID {
	if w.state.NextEntity == 0 {
		w.state.NextEntity = 1
	}

	id := w.state.NextEntity
	w.state.NextEntity++
	return id
}

func (w *World) ensureEntityStores() {
	if w.state.Creatures == nil {
		w.state.Creatures = make(map[EntityID]Creature)
	}
	if w.state.Plants == nil {
		w.state.Plants = make(map[EntityID]Plant)
	}
	if w.state.Structures == nil {
		w.state.Structures = make(map[EntityID]Structure)
	}
}

func (s WorldState) clone() WorldState {
	next := WorldState{
		Tick:        s.Tick,
		NextEntity:  s.NextEntity,
		Creatures:   make(map[EntityID]Creature, len(s.Creatures)),
		Plants:      make(map[EntityID]Plant, len(s.Plants)),
		CreatureIDs: append([]EntityID(nil), s.CreatureIDs...),
		PlantIDs:    append([]EntityID(nil), s.PlantIDs...),

		StructureIDs: append([]EntityID(nil), s.StructureIDs...),
		Structures:   make(map[EntityID]Structure, len(s.Structures)),
	}

	for id, creature := range s.Creatures {
		next.Creatures[id] = creature
	}

	for id, plant := range s.Plants {
		next.Plants[id] = plant
	}

	for id, structure := range s.Structures {
		next.Structures[id] = structure
	}

	return next
}
