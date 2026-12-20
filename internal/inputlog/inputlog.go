// Package inputlog stores a world's input log: one sim.TickRecord per
// committed tick, appended as the world runs. A checkpoint plus the log from
// the checkpoint's tick on reproduces the run with sim.Replay.
//
// The file is JSON Lines. The first line is a header naming the format
// version and the world; every later line is one record. Each record is
// written with a single write that ends in a newline, so a crash mid-write
// can only leave a last line without one. Load drops such a torn line and
// says so: that tick was never durable. How often to Sync is the caller's
// choice, since it decides how many ticks a crash may lose.
package inputlog

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Format is the file format version. Bump it whenever a line changes shape or
// a type it embeds changes its JSON encoding, or when old logs would no longer
// replay, as when format 6 changed the random streams and format 7 the state
// hash. Format 8 added the cell a join may name, and
// format 9 stores, and format 10 tools.
const Format = 10

var (
	ErrFormat = errors.New("unsupported input log format")
	// ErrNotConsecutive means a record does not follow the one before it.
	ErrNotConsecutive = errors.New("input log records are not consecutive")
)

type header struct {
	Format  int    `json:"format"`
	WorldID string `json:"world_id"`
}

type line struct {
	Tick   sim.Tick       `json:"tick"`
	Hash   string         `json:"hash"`
	Inputs sim.TickInputs `json:"inputs"`
}

// Log is a decoded input log.
type Log struct {
	WorldID string
	Records []sim.TickRecord
	// Torn reports that the file ended in a partial line, which was dropped.
	Torn bool
}

// Writer appends records to a log file.
type Writer struct {
	f       *os.File
	next    sim.Tick
	started bool
}

// Create starts a new log at path for the world worldID. It fails if path
// exists. The header is synced, and so is the directory entry, so the file
// itself survives a crash.
func Create(path, worldID string) (w *Writer, err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, fmt.Errorf("create input log: %w", err)
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(path)
		}
	}()

	data, err := json.Marshal(header{Format: Format, WorldID: worldID})
	if err != nil {
		return nil, fmt.Errorf("create input log: %w", err)
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		return nil, fmt.Errorf("create input log: %w", err)
	}
	if err := f.Sync(); err != nil {
		return nil, fmt.Errorf("create input log: %w", err)
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("create input log: %w", err)
	}
	return &Writer{f: f}, nil
}

// Append writes one record. The first record may be for any tick, since a log
// can start at a checkpoint; each later one must be for the next tick. The
// record is durable only after Sync.
func (w *Writer) Append(rec sim.TickRecord) error {
	if w.started && rec.Tick != w.next {
		return fmt.Errorf("%w: appending tick %d after tick %d", ErrNotConsecutive, rec.Tick, w.next-1)
	}
	data, err := json.Marshal(line{Tick: rec.Tick, Hash: rec.Hash.String(), Inputs: rec.Inputs})
	if err != nil {
		return fmt.Errorf("append input log: %w", err)
	}
	if _, err := w.f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("append input log: %w", err)
	}
	w.started, w.next = true, rec.Tick+1
	return nil
}

// Sync makes every appended record durable.
func (w *Writer) Sync() error {
	if err := w.f.Sync(); err != nil {
		return fmt.Errorf("sync input log: %w", err)
	}
	return nil
}

// Close syncs and closes the file.
func (w *Writer) Close() error {
	if err := w.Sync(); err != nil {
		w.f.Close()
		return err
	}
	return w.f.Close()
}

// Decode reads a whole log from r.
func Decode(r io.Reader) (Log, error) {
	br := bufio.NewReader(r)
	readLine := func() ([]byte, bool, error) {
		b, err := br.ReadBytes('\n')
		switch {
		case err == io.EOF && len(b) == 0:
			return nil, false, io.EOF
		case err == io.EOF:
			return b, true, nil // torn: no trailing newline
		case err != nil:
			return nil, false, err
		}
		return b, false, nil
	}
	strict := func(b []byte, v any) error {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		return dec.Decode(v)
	}

	b, torn, err := readLine()
	if err == io.EOF || torn {
		return Log{}, errors.New("decode input log: missing header")
	}
	if err != nil {
		return Log{}, fmt.Errorf("decode input log: %w", err)
	}
	var h header
	if err := strict(b, &h); err != nil {
		return Log{}, fmt.Errorf("decode input log: header: %w", err)
	}
	if h.Format != Format {
		return Log{}, fmt.Errorf("%w: %d, want %d", ErrFormat, h.Format, Format)
	}

	log := Log{WorldID: h.WorldID}
	for n := 2; ; n++ {
		b, torn, err := readLine()
		if err == io.EOF {
			return log, nil
		}
		if err != nil {
			return Log{}, fmt.Errorf("decode input log: %w", err)
		}
		if torn {
			log.Torn = true
			return log, nil
		}
		var l line
		if err := strict(b, &l); err != nil {
			return Log{}, fmt.Errorf("decode input log: line %d: %w", n, err)
		}
		rec := sim.TickRecord{Tick: l.Tick, Inputs: l.Inputs}
		hash, err := hex.DecodeString(l.Hash)
		if err != nil || len(hash) != len(rec.Hash) {
			return Log{}, fmt.Errorf("decode input log: line %d: bad hash %q", n, l.Hash)
		}
		copy(rec.Hash[:], hash)
		if k := len(log.Records); k > 0 && rec.Tick != log.Records[k-1].Tick+1 {
			return Log{}, fmt.Errorf("%w: line %d is tick %d after tick %d", ErrNotConsecutive, n, rec.Tick, log.Records[k-1].Tick)
		}
		log.Records = append(log.Records, rec)
	}
}

// Load reads the log at path.
func Load(path string) (Log, error) {
	f, err := os.Open(path)
	if err != nil {
		return Log{}, fmt.Errorf("load input log: %w", err)
	}
	defer f.Close()
	return Decode(f)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync directory: %w", err)
	}
	return nil
}
