package sim

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// Digest is a SHA-256 digest of a canonical encoding other than the state's:
// a region task or a list of intents. Distributed intent generation uses
// them to identify work and to detect results that were corrupted or that
// conflict with each other.
type Digest [sha256.Size]byte

func (d Digest) String() string {
	return hex.EncodeToString(d[:])
}

// Domain tags. Bump a version whenever its layout changes. The region task's
// also covers how intents follow from the task: v11 has the layout of v10, but
// random streams are derived differently, v12 has stone in the creature and
// structure encodings, v13 food, and v14 tools.
const (
	regionTaskDomain = "simworld/region-task/v14"
	intentsDomain    = "simworld/intents/v1"
)

// HashRegionTask returns the digest of everything that decides a region's
// intents: the world config (its seed keys the random streams), the behavior
// rules and the region input. Layout, big-endian with no padding:
//
//	domain string
//	config: Width i32, Height i32, RegionWidth i32, RegionHeight i32,
//	  InitialPlants i64, InitialHerbivores i64, InitialPredators i64, Seed u64,
//	  Water.Scale i32, Water.Lakes i32, Water.Rivers i32, Water.Reach i32
//	rules: SenseRadius i32, FleeRadius i32, HerbivoreBite i64,
//	  HerbivoreReproduceAt i64, PredatorReproduceAt i64, PredatorSatedAt i64,
//	  HerbivoreSpacing i32, HerbivoreSatedAt i64, HerbivoreAlarmRadius i32,
//	  PersonFleeRadius i32, Night.Cycle i32, Night.Length i32,
//	  Night.PredatorSense i32, HerbivoreEscapeSteps i32, Stroll.Bout i32,
//	  Stroll.Walk i32, Stroll.StepEvery i32, Stroll.Follow i32
//	input: Tick u64, Region.ID u32, Region.Bounds 4 x i32, Window 4 x i32,
//	  len(Creatures) u64, each creature in the state hash layout,
//	  len(Plants) u64, each plant in the state hash layout,
//	  len(Structures) u64, each structure in the state hash layout
func HashRegionTask(config WorldConfig, rules BehaviorRules, in RegionInput) Digest {
	buf := make([]byte, 0, 256+81*len(in.Creatures)+40*len(in.Plants)+41*len(in.Structures))
	buf = append(buf, regionTaskDomain...)

	buf = appendI32(buf, config.Width, config.Height, config.RegionWidth, config.RegionHeight)
	buf = binary.BigEndian.AppendUint64(buf, uint64(int64(config.InitialPlants)))
	buf = binary.BigEndian.AppendUint64(buf, uint64(int64(config.InitialHerbivores)))
	buf = binary.BigEndian.AppendUint64(buf, uint64(int64(config.InitialPredators)))
	buf = binary.BigEndian.AppendUint64(buf, config.Seed)
	buf = appendI32(buf, config.Water.Scale, config.Water.Lakes, config.Water.Rivers, config.Water.Reach)

	buf = appendI32(buf, rules.SenseRadius, rules.FleeRadius)
	for _, v := range []int64{rules.HerbivoreBite, rules.HerbivoreReproduceAt, rules.PredatorReproduceAt, rules.PredatorSatedAt} {
		buf = binary.BigEndian.AppendUint64(buf, uint64(v))
	}
	buf = appendI32(buf, rules.HerbivoreSpacing)
	buf = binary.BigEndian.AppendUint64(buf, uint64(rules.HerbivoreSatedAt))
	buf = appendI32(buf, rules.HerbivoreAlarmRadius, rules.PersonFleeRadius,
		rules.Night.Cycle, rules.Night.Length, rules.Night.PredatorSense,
		rules.HerbivoreEscapeSteps, rules.Stroll.Bout, rules.Stroll.Walk, rules.Stroll.StepEvery, rules.Stroll.Follow)

	buf = binary.BigEndian.AppendUint64(buf, uint64(in.Tick))
	buf = binary.BigEndian.AppendUint32(buf, uint32(in.Region.ID))
	buf = appendRect(buf, in.Region.Bounds)
	buf = appendRect(buf, in.Window)
	buf = binary.BigEndian.AppendUint64(buf, uint64(len(in.Creatures)))
	for _, c := range in.Creatures {
		buf = appendCreatureEncoding(buf, c.ID, c)
	}
	buf = binary.BigEndian.AppendUint64(buf, uint64(len(in.Plants)))
	for _, p := range in.Plants {
		buf = appendPlantEncoding(buf, p.ID, p)
	}
	buf = binary.BigEndian.AppendUint64(buf, uint64(len(in.Structures)))
	for _, st := range in.Structures {
		buf = appendStructureEncoding(buf, st.ID, st)
	}
	return sha256.Sum256(buf)
}

// HashIntents returns the digest of a list of intents, in their order.
// Layout, big-endian with no padding:
//
//	domain string
//	len(Move) u64, each: ActorID u64, To.X i32, To.Y i32
//	len(Feed) u64, each: ActorID u64, TargetID u64, Amount i64
//	len(Reproduce) u64, each: ParentID u64, To.X i32, To.Y i32
//
// Nil and empty lists encode the same.
func HashIntents(in Intents) Digest {
	buf := make([]byte, 0, 64+16*len(in.Move)+24*len(in.Feed)+16*len(in.Reproduce))
	buf = append(buf, intentsDomain...)
	buf = binary.BigEndian.AppendUint64(buf, uint64(len(in.Move)))
	for _, m := range in.Move {
		buf = binary.BigEndian.AppendUint64(buf, uint64(m.ActorID))
		buf = appendI32(buf, m.To.X, m.To.Y)
	}
	buf = binary.BigEndian.AppendUint64(buf, uint64(len(in.Feed)))
	for _, f := range in.Feed {
		buf = binary.BigEndian.AppendUint64(buf, uint64(f.ActorID))
		buf = binary.BigEndian.AppendUint64(buf, uint64(f.TargetID))
		buf = binary.BigEndian.AppendUint64(buf, uint64(f.Amount))
	}
	buf = binary.BigEndian.AppendUint64(buf, uint64(len(in.Reproduce)))
	for _, r := range in.Reproduce {
		buf = binary.BigEndian.AppendUint64(buf, uint64(r.ParentID))
		buf = appendI32(buf, r.To.X, r.To.Y)
	}
	return sha256.Sum256(buf)
}

func appendI32(buf []byte, vs ...int32) []byte {
	for _, v := range vs {
		buf = binary.BigEndian.AppendUint32(buf, uint32(v))
	}
	return buf
}

func appendRect(buf []byte, r Rect) []byte {
	return appendI32(buf, r.MinX, r.MinY, r.MaxX, r.MaxY)
}
