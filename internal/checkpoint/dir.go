package checkpoint

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Directories of checkpoints, one file per saved tick, let a run that
// crashes resume from its last durable state.

const (
	dirPrefix = "checkpoint-"
	dirSuffix = ".json"
)

// ErrNoCheckpoint is returned by LoadNewest when a directory holds no
// usable checkpoint.
var ErrNoCheckpoint = errors.New("no valid checkpoint")

// FileName is the name of the checkpoint of tick in a checkpoint directory.
// Ticks are zero-padded, so names sort in tick order.
func FileName(tick sim.Tick) string {
	return fmt.Sprintf("%s%020d%s", dirPrefix, uint64(tick), dirSuffix)
}

// SaveInDir saves cp into dir under FileName, atomically.
func SaveInDir(dir string, cp sim.Checkpoint) (string, error) {
	path := filepath.Join(dir, FileName(cp.State.Tick))
	return path, Save(path, cp)
}

// Skipped is a checkpoint file LoadNewest passed over, and why.
type Skipped struct {
	Path string
	Err  error
}

// LoadNewest returns the checkpoint with the highest tick in dir that
// loads, verifies its hash and passes the commit-time state checks. Newer
// files that fail (truncated by a crash, corrupted on disk) are skipped and
// reported. Temporary files from an interrupted Save are ignored. It returns
// ErrNoCheckpoint, with the skipped files, when nothing in dir is usable.
func LoadNewest(dir string) (sim.Checkpoint, string, []Skipped, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return sim.Checkpoint{}, "", nil, ErrNoCheckpoint
		}
		return sim.Checkpoint{}, "", nil, err
	}
	type candidate struct {
		tick uint64
		path string
	}
	var candidates []candidate
	for _, e := range entries {
		name := e.Name()
		digits, ok := strings.CutPrefix(name, dirPrefix)
		if !ok || e.IsDir() {
			continue
		}
		if digits, ok = strings.CutSuffix(digits, dirSuffix); !ok {
			continue // includes Save's temporary files
		}
		tick, err := strconv.ParseUint(digits, 10, 64)
		if err != nil {
			continue
		}
		candidates = append(candidates, candidate{tick, filepath.Join(dir, name)})
	}
	slices.SortFunc(candidates, func(a, b candidate) int { return -cmpUint(a.tick, b.tick) })

	var skipped []Skipped
	for _, c := range candidates {
		cp, err := Load(c.path)
		if err == nil && uint64(cp.State.Tick) != c.tick {
			err = fmt.Errorf("file name says tick %d, state is at tick %d", c.tick, cp.State.Tick)
		}
		if err == nil {
			_, err = sim.Restore(cp) // the same state checks as a commit
		}
		if err != nil {
			skipped = append(skipped, Skipped{Path: c.path, Err: err})
			continue
		}
		return cp, c.path, skipped, nil
	}
	return sim.Checkpoint{}, "", skipped, ErrNoCheckpoint
}

func cmpUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
