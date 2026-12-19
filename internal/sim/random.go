package sim

type DecisionKind uint64

const (
	DecisionKindMovementIntent     DecisionKind = 1
	DecisionKindFeedingIntent      DecisionKind = 2
	DecisionKindReproductionIntent DecisionKind = 3
	DecisionKindPlantSeeding       DecisionKind = 4
	DecisionKindPlantSprouting     DecisionKind = 5
	DecisionKindInitialPlacement   DecisionKind = 6
	// 7 was the draw that assigned a joining player a herbivore. Do not
	// reuse it.
	DecisionKindFertility   DecisionKind = 8
	DecisionKindImmigration DecisionKind = 9
	DecisionKindTreeGrowth  DecisionKind = 10
	DecisionKindPersonSpawn DecisionKind = 11
	DecisionKindWorkOrder   DecisionKind = 12
	// DecisionKindStroll streams are keyed by a bout number in place of the
	// tick (see StrollRules).
	DecisionKindStroll        DecisionKind = 13
	DecisionKindLakes         DecisionKind = 14
	DecisionKindRivers        DecisionKind = 15
	DecisionKindRock          DecisionKind = 16
	DecisionKindOutcropGrowth DecisionKind = 17
)

const pcgMultiplier uint64 = 6364136223846793005

type DecisionRandom struct {
	state uint64
	inc   uint64
}

// NewDecisionRandom returns the stream for one decision. Every value of the
// tuple goes through SplitMix64 before the next is added, so tuples that differ
// in any value, or in the order of their values, get unrelated streams.
func NewDecisionRandom(seed uint64, tick Tick, actorID EntityID, kind DecisionKind, ordinal uint64) DecisionRandom {
	initialState := uint64(0)
	for _, value := range [...]uint64{seed, uint64(tick), uint64(actorID), uint64(kind), ordinal} {
		initialState = splitmix64(initialState + value)
	}
	stream := splitmix64(initialState)

	r := DecisionRandom{
		inc: (stream << 1) | 1,
	}
	r.advance()
	r.state += initialState
	r.advance()

	return r
}

func (r *DecisionRandom) Uint32() uint32 {
	return r.advance()
}

func (r DecisionRandom) State() uint64 {
	return r.state
}

func (r DecisionRandom) Increment() uint64 {
	return r.inc
}

// splitmix64 returns the first output of a SplitMix64 generator whose state is
// z. It maps the 64-bit values one to one.
func splitmix64(z uint64) uint64 {
	z += 0x9e3779b97f4a7c15
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *DecisionRandom) advance() uint32 {
	oldState := r.state
	r.state = oldState*pcgMultiplier + r.inc

	xorshifted := uint32(((oldState >> 18) ^ oldState) >> 27)
	rot := uint32(oldState >> 59)
	return (xorshifted >> rot) | (xorshifted << ((-rot) & 31))
}
