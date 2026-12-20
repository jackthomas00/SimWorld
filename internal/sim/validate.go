package sim

import "fmt"

func validateState(
	config WorldConfig,
	state WorldState,
) error {
	if config.Width <= 0 {
		return fmt.Errorf("world width must be positive: %d", config.Width)
	}
	if config.Height <= 0 {
		return fmt.Errorf("world height must be positive: %d", config.Height)
	}
	if config.RegionWidth <= 0 {
		return fmt.Errorf("region width must be positive: %d", config.RegionWidth)
	}
	if config.RegionHeight <= 0 {
		return fmt.Errorf("region height must be positive: %d", config.RegionHeight)
	}
	if config.RegionWidth > config.Width {
		return fmt.Errorf("region width %d exceeds world width %d", config.RegionWidth, config.Width)
	}
	if config.RegionHeight > config.Height {
		return fmt.Errorf("region height %d exceeds world height %d", config.RegionHeight, config.Height)
	}

	if err := config.validateWater(); err != nil {
		return err
	}

	seen := make(map[EntityID]string, len(state.Creatures)+len(state.Plants)+len(state.Structures))
	creaturePositions := make(map[Position]EntityID, len(state.Creatures))

	if err := validateCreatures(config, state, seen, creaturePositions); err != nil {
		return err
	}
	if err := validatePlants(config, state, seen); err != nil {
		return err
	}
	if err := validateStructures(config, state, seen, creaturePositions); err != nil {
		return err
	}
	if err := validateDry(config, state); err != nil {
		return err
	}
	if err := validateNextEntity(state.NextEntity, seen); err != nil {
		return err
	}

	return nil
}

// validateDry checks that no living creature or plant and no structure is in
// the water.
func validateDry(config WorldConfig, state WorldState) error {
	water := waterFor(config)
	if water == nil {
		return nil
	}
	for _, id := range state.CreatureIDs {
		if c := state.Creatures[id]; c.IsAlive() && water.at(c.Position) {
			return fmt.Errorf("living creature %d is in the water at (%d,%d)", id, c.Position.X, c.Position.Y)
		}
	}
	for _, id := range state.PlantIDs {
		if p := state.Plants[id]; p.IsAlive() && water.at(p.Position) {
			return fmt.Errorf("living plant %d is in the water at (%d,%d)", id, p.Position.X, p.Position.Y)
		}
	}
	for _, id := range state.StructureIDs {
		if st := state.Structures[id]; water.at(st.Position) {
			return fmt.Errorf("structure %d is in the water at (%d,%d)", id, st.Position.X, st.Position.Y)
		}
	}
	return nil
}

func validateCreatures(
	config WorldConfig,
	state WorldState,
	seen map[EntityID]string,
	creaturePositions map[Position]EntityID,
) error {
	creatureIDs := make(map[EntityID]struct{}, len(state.CreatureIDs))
	controlled := make(map[PlayerID]EntityID)
	for index, id := range state.CreatureIDs {
		if id == 0 {
			return fmt.Errorf("creature ID slice contains zero ID at index %d", index)
		}
		if _, duplicate := creatureIDs[id]; duplicate {
			return fmt.Errorf("creature ID slice contains duplicate ID %d", id)
		}
		if _, exists := state.Creatures[id]; !exists {
			return fmt.Errorf("creature ID slice contains ID %d missing from creature map", id)
		}
		creatureIDs[id] = struct{}{}
	}

	for id, creature := range state.Creatures {
		if id == 0 {
			return fmt.Errorf("creature map contains zero ID")
		}
		if creature.ID != id {
			return fmt.Errorf("creature map key %d does not match creature ID %d", id, creature.ID)
		}
		if _, exists := creatureIDs[id]; !exists {
			return fmt.Errorf("creature map contains ID %d missing from creature ID slice", id)
		}
		if owner, duplicate := seen[id]; duplicate {
			return fmt.Errorf("creature ID %d duplicates %s", id, owner)
		}
		seen[id] = "existing entity ID"

		if !creature.Position.InBounds(config.Width, config.Height) {
			return fmt.Errorf("creature %d position (%d,%d) is outside world bounds %dx%d", id, creature.Position.X, creature.Position.Y, config.Width, config.Height)
		}
		if err := validateEnergyHealth("creature", id, creature.Energy, creature.Health); err != nil {
			return err
		}
		if creature.Wood < 0 {
			return fmt.Errorf("creature %d carries negative wood %d", id, creature.Wood)
		}
		if creature.Stone < 0 {
			return fmt.Errorf("creature %d carries negative stone %d", id, creature.Stone)
		}
		if creature.Seeds < 0 {
			return fmt.Errorf("creature %d carries negative seeds %d", id, creature.Seeds)
		}
		if creature.Tool < 0 {
			return fmt.Errorf("creature %d has a tool with negative uses %d", id, creature.Tool)
		}
		if creature.Food < 0 {
			return fmt.Errorf("creature %d carries negative food %d", id, creature.Food)
		}
		if creature.IsAlive() {
			if occupant, occupied := creaturePositions[creature.Position]; occupied {
				return fmt.Errorf("living creatures %d and %d occupy position (%d,%d)", occupant, id, creature.Position.X, creature.Position.Y)
			}
			creaturePositions[creature.Position] = id

			if person := creature.Kind == KindPerson; person != (creature.Controller != NoPlayer) {
				return fmt.Errorf("living creature %d has kind %d and controller %d: people have a controller and nothing else does", id, creature.Kind, creature.Controller)
			}
			if creature.Controller != NoPlayer {
				if other, taken := controlled[creature.Controller]; taken {
					return fmt.Errorf("living creatures %d and %d share controller %d", min(other, id), max(other, id), creature.Controller)
				}
				controlled[creature.Controller] = id
			}
		}
	}

	return nil
}

func validatePlants(config WorldConfig, state WorldState, seen map[EntityID]string) error {
	plantIDs := make(map[EntityID]struct{}, len(state.PlantIDs))
	for index, id := range state.PlantIDs {
		if id == 0 {
			return fmt.Errorf("plant ID slice contains zero ID at index %d", index)
		}
		if _, duplicate := plantIDs[id]; duplicate {
			return fmt.Errorf("plant ID slice contains duplicate ID %d", id)
		}
		if _, exists := state.Plants[id]; !exists {
			return fmt.Errorf("plant ID slice contains ID %d missing from plant map", id)
		}
		plantIDs[id] = struct{}{}
	}

	for id, plant := range state.Plants {
		if id == 0 {
			return fmt.Errorf("plant map contains zero ID")
		}
		if plant.ID != id {
			return fmt.Errorf("plant map key %d does not match plant ID %d", id, plant.ID)
		}
		if _, exists := plantIDs[id]; !exists {
			return fmt.Errorf("plant map contains ID %d missing from plant ID slice", id)
		}
		if owner, duplicate := seen[id]; duplicate {
			return fmt.Errorf("plant ID %d duplicates %s", id, owner)
		}
		seen[id] = "existing entity ID"

		if !plant.Position.InBounds(config.Width, config.Height) {
			return fmt.Errorf("plant %d position (%d,%d) is outside world bounds %dx%d", id, plant.Position.X, plant.Position.Y, config.Width, config.Height)
		}
		if err := validateEnergyHealth("plant", id, plant.Energy, plant.Health); err != nil {
			return err
		}
	}

	return nil
}

// validateStructures checks each structure and that nothing shares its cell:
// no other structure, living creature or living plant. The one exception is a
// person in a door or bed.
func validateStructures(
	config WorldConfig,
	state WorldState,
	seen map[EntityID]string,
	creaturePositions map[Position]EntityID,
) error {
	structureIDs := make(map[EntityID]struct{}, len(state.StructureIDs))
	for index, id := range state.StructureIDs {
		if id == 0 {
			return fmt.Errorf("structure ID slice contains zero ID at index %d", index)
		}
		if _, duplicate := structureIDs[id]; duplicate {
			return fmt.Errorf("structure ID slice contains duplicate ID %d", id)
		}
		if _, exists := state.Structures[id]; !exists {
			return fmt.Errorf("structure ID slice contains ID %d missing from structure map", id)
		}
		structureIDs[id] = struct{}{}
	}

	positions := make(map[Position]EntityID, len(state.Structures))
	for id, structure := range state.Structures {
		if id == 0 {
			return fmt.Errorf("structure map contains zero ID")
		}
		if structure.ID != id {
			return fmt.Errorf("structure map key %d does not match structure ID %d", id, structure.ID)
		}
		if _, exists := structureIDs[id]; !exists {
			return fmt.Errorf("structure map contains ID %d missing from structure ID slice", id)
		}
		if owner, duplicate := seen[id]; duplicate {
			return fmt.Errorf("structure ID %d duplicates %s", id, owner)
		}
		seen[id] = "existing entity ID"

		if structure.Kind < StructureTree || structure.Kind > StructureStore {
			return fmt.Errorf("structure %d has unknown kind %d", id, structure.Kind)
		}
		if !structure.Position.InBounds(config.Width, config.Height) {
			return fmt.Errorf("structure %d position (%d,%d) is outside world bounds %dx%d", id, structure.Position.X, structure.Position.Y, config.Width, config.Height)
		}
		if !structure.stocked() {
			holds := "wood and no stone"
			switch structure.Kind {
			case StructureOutcrop:
				holds = "stone and no wood"
			case StructureBed, StructureHearth:
				holds = "wood or stone"
			case StructureStore:
				holds = "no less than nothing"
			}
			return fmt.Errorf("structure %d must hold %s: it holds %d wood, %d stone and %d food", id, holds, structure.Wood, structure.Stone, structure.Food)
		}
		if other, taken := positions[structure.Position]; taken {
			return fmt.Errorf("structures %d and %d share position (%d,%d)", min(other, id), max(other, id), structure.Position.X, structure.Position.Y)
		}
		positions[structure.Position] = id
		if creature, taken := creaturePositions[structure.Position]; taken && !passes(state.Creatures[creature].Kind, structure.Kind) {
			return fmt.Errorf("living creature %d is inside structure %d at (%d,%d)", creature, id, structure.Position.X, structure.Position.Y)
		}
	}
	if len(positions) == 0 {
		return nil
	}
	for _, id := range state.PlantIDs {
		plant := state.Plants[id]
		if structure, taken := positions[plant.Position]; taken && plant.IsAlive() {
			return fmt.Errorf("living plant %d is inside structure %d at (%d,%d)", id, structure, plant.Position.X, plant.Position.Y)
		}
	}
	return nil
}

func validateEnergyHealth(entityType string, id EntityID, energy int64, health int32) error {
	if energy < 0 {
		return fmt.Errorf("%s %d has negative energy %d", entityType, id, energy)
	}
	if health < 0 {
		return fmt.Errorf("%s %d has negative health %d", entityType, id, health)
	}
	if health == 0 && energy != 0 {
		return fmt.Errorf("%s %d has zero health with nonzero energy %d", entityType, id, energy)
	}
	if health > 0 && energy == 0 {
		return fmt.Errorf("%s %d has positive health with zero energy", entityType, id)
	}

	return nil
}

func validateNextEntity(next EntityID, seen map[EntityID]string) error {
	if next == 0 {
		return fmt.Errorf("NextEntity must be nonzero")
	}
	if next == EntityID(^uint64(0)) {
		return fmt.Errorf("NextEntity %d cannot be allocated without overflow", next)
	}
	if owner, exists := seen[next]; exists {
		return fmt.Errorf("NextEntity %d collides with %s", next, owner)
	}

	return nil
}
