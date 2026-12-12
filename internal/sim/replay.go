package sim

import (
	"errors"
	"fmt"
)

// Replay: a world with players is reproduced by a checkpoint plus the record
// of every tick's inputs from the checkpoint's tick on. A tick is a pure
// function of the config, the rules, S_t and its inputs, so stepping the
// restored world with the recorded inputs reaches the recorded hashes.

var (
	// ErrLogGap means the records do not continue from the world's tick.
	ErrLogGap = errors.New("input log does not continue from the world's tick")
	// ErrReplayDiverged means a replayed tick reached a different state than
	// the one recorded.
	ErrReplayDiverged = errors.New("replayed tick does not match the recorded hash")
)

// TickRecord is one committed tick in the input log: the tick it ran from
// (S_t's tick), every submitted input in canonical order, rejected ones
// included, and the hash of the state it committed (S_{t+1}). Ticks without
// inputs get a record too, so a gap is always detectable and every record
// checks one state.
type TickRecord struct {
	Tick   Tick
	Inputs TickInputs
	Hash   StateHash
}

// StepRecorded runs StepWith and returns the tick's record along with its
// report. The record is built under the same lock as the tick, so it always
// describes exactly the tick that committed. A failed tick returns no record:
// it changed nothing, so there is nothing to replay.
func (w *World) StepRecorded(inputs TickInputs) (TickRecord, TickReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	tick := w.state.Tick
	report, err := w.step(inputs)
	if err != nil {
		return TickRecord{}, TickReport{}, err
	}
	return TickRecord{Tick: tick, Inputs: inputs.Canonical(), Hash: w.state.Hash()}, report, nil
}

// Replay steps w through records and checks every resulting hash. Records
// for ticks before w's tick are skipped, so one log can serve every
// checkpoint taken during it; the rest must start at w's tick and be
// consecutive. It returns the number of ticks that matched. On a mismatch it
// stops and the error names the tick: w has already committed that diverged
// tick, so it is one tick past the last match and should be discarded.
func Replay(w *World, records []TickRecord) (int, error) {
	replayed := 0
	for _, rec := range records {
		now := w.Tick()
		if rec.Tick < now && replayed == 0 {
			continue
		}
		if rec.Tick != now {
			return replayed, fmt.Errorf("%w: record for tick %d, world at tick %d", ErrLogGap, rec.Tick, now)
		}
		if _, err := w.StepWith(rec.Inputs); err != nil {
			return replayed, fmt.Errorf("replay tick %d: %w", rec.Tick, err)
		}
		if got := w.StateHash(); got != rec.Hash {
			return replayed, fmt.Errorf("%w: tick %d committed %s, recorded %s", ErrReplayDiverged, rec.Tick, got, rec.Hash)
		}
		replayed++
	}
	return replayed, nil
}
