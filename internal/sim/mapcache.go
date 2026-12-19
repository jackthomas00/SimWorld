package sim

import (
	"slices"
	"sync"
)

// mapCache remembers the last maxCachedMaps maps built for worlds' terrain. A
// map is a pure function of its key and read-only once built, so remembering
// it cannot change a result. The zero value is empty and ready to use.
type mapCache[K comparable, M any] struct {
	mu    sync.Mutex
	byKey map[K]M
	order []K // oldest first
}

const maxCachedMaps = 64

// get returns the map for key, building it if it is not remembered.
func (c *mapCache[K, M]) get(key K, build func() M) M {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m, ok := c.byKey[key]; ok {
		return m
	}
	m := build()
	if c.byKey == nil {
		c.byKey = map[K]M{}
	}
	if len(c.order) == maxCachedMaps {
		delete(c.byKey, c.order[0])
		c.order = slices.Delete(c.order, 0, 1)
	}
	c.byKey[key] = m
	c.order = append(c.order, key)
	return m
}
