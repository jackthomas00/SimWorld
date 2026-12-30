package sim

import "testing"

func TestDecisionRandomMatchesTickSemanticsVector(t *testing.T) {
	rng := NewDecisionRandom(
		0x0123456789abcdef,
		Tick(42),
		EntityID(1001),
		DecisionKindMovementIntent,
		0,
	)

	if rng.State() != 0x4dcaa1b71833d435 {
		t.Fatalf("state before first output = %#016x, want 0x4dcaa1b71833d435", rng.State())
	}
	if rng.Increment() != 0x2344e4c477ff96bf {
		t.Fatalf("increment = %#016x, want 0x2344e4c477ff96bf", rng.Increment())
	}

	want := []uint32{
		0x5b5cab2c,
		0x0a2187a8,
		0x09b71873,
		0xed11122f,
		0xa5251d0a,
	}
	for i, expected := range want {
		if got := rng.Uint32(); got != expected {
			t.Fatalf("output %d = %#08x, want %#08x", i, got, expected)
		}
	}
}

// TestDecisionRandomStreamsAreIndependent compares the streams of every tuple
// of small values with each other, which covers tuples with equal sums and
// tuples with the same values in another order.
func TestDecisionRandomStreamsAreIndependent(t *testing.T) {
	type tuple [5]uint64
	stream := func(v tuple) [4]uint32 {
		rng := NewDecisionRandom(v[0], Tick(v[1]), EntityID(v[2]), DecisionKind(v[3]), v[4])
		return [4]uint32{rng.Uint32(), rng.Uint32(), rng.Uint32(), rng.Uint32()}
	}

	// The pairs that the sum of the values could not tell apart.
	base := tuple{1, 10, 5, 1, 0}
	for name, other := range map[string]tuple{
		"next actor at the previous tick": {1, 9, 6, 1, 0},
		"next seed, previous actor":       {2, 10, 4, 1, 0},
		"another kind":                    {1, 10, 3, 3, 0},
		"next ordinal, previous tick":     {1, 9, 5, 1, 1},
		"tick and actor swapped":          {1, 5, 10, 1, 0},
		"seed and tick swapped":           {10, 1, 5, 1, 0},
		"kind and ordinal swapped":        {1, 10, 5, 0, 1},
	} {
		if stream(base) == stream(other) {
			t.Errorf("%s: %v and %v have the same stream", name, base, other)
		}
	}

	const n = 8
	seen := make(map[[4]uint32]tuple, n*n*n*n*n)
	for i := range uint64(n * n * n * n * n) {
		v := tuple{i % n, i / n % n, i / (n * n) % n, i / (n * n * n) % n, i / (n * n * n * n)}
		s := stream(v)
		if other, ok := seen[s]; ok {
			t.Fatalf("%v and %v have the same stream", v, other)
		}
		seen[s] = v
	}
}

// Neighboring values of each key give draws that agree no more often than
// chance, also when one stream is read a few draws behind the other.
func TestDecisionRandomNeighborsAreUncorrelated(t *testing.T) {
	const streams, draws, lag = 2000, 8, 3
	for key, name := range []string{"seed", "tick", "actor", "kind", "ordinal"} {
		for shift := range lag + 1 {
			same, total := 0, 0
			for i := range uint64(streams) {
				v := [5]uint64{3, 100, 40, 1, 0}
				v[key] += i
				a := NewDecisionRandom(v[0], Tick(v[1]), EntityID(v[2]), DecisionKind(v[3]), v[4])
				v[key]++
				b := NewDecisionRandom(v[0], Tick(v[1]), EntityID(v[2]), DecisionKind(v[3]), v[4])
				for range shift {
					a.Uint32()
				}
				for range draws {
					if a.Uint32()%16 == b.Uint32()%16 {
						same++
					}
					total++
				}
			}
			// 1000 expected of 16000, with a standard deviation of 31.
			if want := total / 16; same < want-200 || same > want+200 {
				t.Errorf("neighboring %ss, %d draws behind: %d of %d draws agree, want about %d", name, shift, same, total, want)
			}
		}
	}
}
