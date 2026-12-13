package sim

import (
	"cmp"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
)

// DefaultTileSize is the tile edge used when Parallelism.TileSize is zero.
const DefaultTileSize = 32

// Parallelism configures how the behavior generator spreads intent
// generation over goroutines. It is an execution setting, not part of the
// simulation: every setting produces the same intents, so it is not stored in
// checkpoints or covered by the state hash.
type Parallelism struct {
	// Workers is the number of goroutines generating intents. Zero or one
	// generates sequentially on the calling goroutine.
	Workers int
	// TileSize is the edge, in cells, of the square tiles that creatures are
	// grouped into by position. Each tile is one unit of work. Zero means
	// DefaultTileSize.
	TileSize int32
}

// Validate reports whether p can drive a generator.
func (p Parallelism) Validate() error {
	if p.Workers < 0 {
		return fmt.Errorf("workers must be non-negative: %d", p.Workers)
	}
	if p.TileSize < 0 {
		return fmt.Errorf("tile size must be non-negative: %d", p.TileSize)
	}
	return nil
}

// sequential reports whether p generates on the calling goroutine.
func (p Parallelism) sequential() bool {
	return p.Workers <= 1
}

func (p Parallelism) tileSize() int32 {
	if p.TileSize == 0 {
		return DefaultTileSize
	}
	return p.TileSize
}

// NewParallelBehaviorGenerator is NewBehaviorGenerator with intent generation
// spread over p.Workers goroutines. Its intents are identical to the
// sequential generator's, element for element.
//
// The snapshot is indexed once and shared read-only. Living creatures are
// grouped by the tile their snapshot position falls in, keeping ascending ID
// order within each tile, and workers take whole tiles from a shared counter.
// Each tile writes only its own result. The results are then merged by actor
// ID, which restores the sequential order: the sequential generator emits
// intents in ascending actor ID order, and a creature's intents all come from
// one tile, in the order that creature emitted them.
//
// Partitioning cannot change what a creature decides, because its decision
// reads only the shared snapshot index and its own random streams, which are
// keyed by actor ID rather than by tile or goroutine.
func NewParallelBehaviorGenerator(rules BehaviorRules, p Parallelism) (IntentGenerator, error) {
	if err := rules.Validate(); err != nil {
		return nil, err
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if p.sequential() {
		return NewBehaviorGenerator(rules)
	}

	return func(config WorldConfig, snapshot WorldState) (Intents, error) {
		b := newBehavior(config, snapshot, rules)
		tiles := b.tiles(sortedIDs(snapshot.CreatureIDs), p.tileSize())
		if len(tiles) <= 1 {
			var out Intents
			for _, ids := range tiles {
				b.generateFor(ids, &out)
			}
			return out, nil
		}
		return mergeIntents(b.generateTiles(tiles, p.Workers)), nil
	}, nil
}

// tiles groups the living creatures in ids, which must be ascending, by the
// tile their position falls in. Empty tiles are dropped; the rest keep
// row-major tile order and ascending IDs.
func (b *behavior) tiles(ids []EntityID, size int32) [][]EntityID {
	tilesX := int((b.config.Width + size - 1) / size)
	tilesY := int((b.config.Height + size - 1) / size)
	byTile := make([][]EntityID, tilesX*tilesY)
	for _, id := range ids {
		c, ok := b.snapshot.Creatures[id]
		if !ok || !c.IsAlive() {
			continue
		}
		// A valid state has no creature outside the world. Clamping keeps an
		// invalid one in some tile, where it is generated exactly as the
		// sequential generator would.
		tx := min(max(int(c.Position.X/size), 0), tilesX-1)
		ty := min(max(int(c.Position.Y/size), 0), tilesY-1)
		t := ty*tilesX + tx
		byTile[t] = append(byTile[t], id)
	}
	return slices.DeleteFunc(byTile, func(ids []EntityID) bool { return len(ids) == 0 })
}

// generateTiles generates each tile's intents on up to workers goroutines and
// returns them in tile order. A panic in a worker is re-raised on the calling
// goroutine, as it would be in sequential generation.
func (b *behavior) generateTiles(tiles [][]EntityID, workers int) []Intents {
	results := make([]Intents, len(tiles))
	var (
		next      atomic.Int64
		wg        sync.WaitGroup
		panicOnce sync.Once
		panicked  any
	)
	for range min(workers, len(tiles)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					panicOnce.Do(func() { panicked = r })
				}
			}()
			for {
				t := int(next.Add(1) - 1)
				if t >= len(tiles) {
					return
				}
				b.generateFor(tiles[t], &results[t])
			}
		}()
	}
	wg.Wait()
	if panicked != nil {
		panic(panicked)
	}
	return results
}

// MergeIntents merges intents generated for disjoint sets of creatures, such
// as the regions of a partition, into the order the sequential generator
// emits: each list sorted by actor ID, keeping each creature's own order.
func MergeIntents(parts []Intents) Intents {
	return mergeIntents(parts)
}

// mergeIntents concatenates per-tile intents and orders each list by actor
// ID. The sort is stable, so a creature's intents keep the order it emitted
// them in.
func mergeIntents(parts []Intents) Intents {
	var out Intents
	for _, part := range parts {
		out.Move = append(out.Move, part.Move...)
		out.Feed = append(out.Feed, part.Feed...)
		out.Reproduce = append(out.Reproduce, part.Reproduce...)
	}
	slices.SortStableFunc(out.Move, func(a, b MoveIntent) int { return cmp.Compare(a.ActorID, b.ActorID) })
	slices.SortStableFunc(out.Feed, func(a, b FeedIntent) int { return cmp.Compare(a.ActorID, b.ActorID) })
	slices.SortStableFunc(out.Reproduce, func(a, b ReproductionIntent) int { return cmp.Compare(a.ParentID, b.ParentID) })
	return out
}
