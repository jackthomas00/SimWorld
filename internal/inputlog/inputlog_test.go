package inputlog

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/sim"
)

// play runs ticks with two players who join when they have no creature and
// otherwise step east, appending every tick's record to w.
func play(t *testing.T, world *sim.World, w *Writer, ticks int) []sim.TickRecord {
	t.Helper()
	var records []sim.TickRecord
	for range ticks {
		state := world.State()
		owned := map[sim.PlayerID]sim.EntityID{}
		for _, id := range state.CreatureIDs {
			if c := state.Creatures[id]; c.Controller != sim.NoPlayer {
				owned[c.Controller] = id
			}
		}
		var in sim.TickInputs
		for _, player := range []sim.PlayerID{2, 1} {
			id, ok := owned[player]
			if !ok {
				in.Joins = append(in.Joins, sim.Join{Player: player})
				continue
			}
			c := state.Creatures[id]
			to := c.Position
			to.X = (to.X + 1) % world.Config().Width
			in.Move = append(in.Move, sim.PlayerMove{Player: player, Intent: sim.MoveIntent{ActorID: id, To: to}})
			// Mostly refused, but the log keeps every input.
			in.Build = append(in.Build, sim.PlayerBuild{Player: player, Intent: sim.BuildIntent{ActorID: id, To: c.Position}})
			in.Plant = append(in.Plant, sim.PlayerPlant{Player: player, Intent: sim.PlantIntent{ActorID: id, To: c.Position}})
			in.Gather = append(in.Gather, sim.PlayerGather{Player: player, Intent: sim.GatherIntent{ActorID: id, TargetID: id}})
		}
		rec, _, err := world.StepRecorded(in)
		if err != nil {
			t.Fatalf("tick %d: %v", state.Tick, err)
		}
		if w != nil {
			if err := w.Append(rec); err != nil {
				t.Fatalf("Append: %v", err)
			}
		}
		records = append(records, rec)
	}
	return records
}

func newWorld(t *testing.T) *sim.World {
	t.Helper()
	w, err := sim.DefaultExperiment().NewWorld(3)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// End to end through disk: a checkpoint file plus a log file reproduce a run
// with players, including from a checkpoint taken partway through the log.
func TestCheckpointPlusLogReplaysRun(t *testing.T) {
	dir := t.TempDir()
	world := newWorld(t)
	logPath := filepath.Join(dir, "inputs.jsonl")
	w, err := Create(logPath, world.ID())
	if err != nil {
		t.Fatal(err)
	}

	saveAt := func(name string) {
		cp, err := world.Checkpoint()
		if err != nil {
			t.Fatal(err)
		}
		if err := checkpoint.Save(filepath.Join(dir, name), cp); err != nil {
			t.Fatal(err)
		}
	}
	saveAt("start.json")
	play(t, world, w, 30)
	saveAt("mid.json")
	play(t, world, w, 30)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	log, err := Load(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if log.WorldID != world.ID() || log.Torn || len(log.Records) != 60 {
		t.Fatalf("loaded log: world %q, torn %v, %d records", log.WorldID, log.Torn, len(log.Records))
	}
	for name, want := range map[string]int{"start.json": 60, "mid.json": 30} {
		cp, err := checkpoint.Load(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		replay, err := sim.Restore(cp)
		if err != nil {
			t.Fatal(err)
		}
		n, err := sim.Replay(replay, log.Records)
		if err != nil {
			t.Fatalf("replay from %s: %v", name, err)
		}
		if n != want || replay.StateHash() != world.StateHash() {
			t.Fatalf("replay from %s: %d ticks, hash match %v", name, n, replay.StateHash() == world.StateHash())
		}
	}
}

func TestDecodeRoundTripsRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	w, err := Create(path, "w1")
	if err != nil {
		t.Fatal(err)
	}
	want := play(t, newWorld(t), w, 10)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	log, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(log.Records, want) {
		t.Fatalf("records changed across the file:\n got %+v\nwant %+v", log.Records, want)
	}
}

// A crash mid-write leaves a last line without a newline. That tick was never
// durable: Load drops it and reports the log as torn.
func TestLoadDropsTornLastLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	w, err := Create(path, "w1")
	if err != nil {
		t.Fatal(err)
	}
	play(t, newWorld(t), w, 5)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"tick":5,"ha`); err != nil {
		t.Fatal(err)
	}
	f.Close()

	log, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !log.Torn || len(log.Records) != 5 {
		t.Fatalf("torn %v, %d records; want torn with 5 records", log.Torn, len(log.Records))
	}
}

func TestDecodeRejectsBadLogs(t *testing.T) {
	var buf bytes.Buffer
	path := filepath.Join(t.TempDir(), "log.jsonl")
	w, err := Create(path, "w1")
	if err != nil {
		t.Fatal(err)
	}
	play(t, newWorld(t), w, 3)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(data), "\n") // header, 3 records, ""
	join := func(ls ...string) []byte { return []byte(strings.Join(ls, "")) }

	tests := []struct {
		name string
		data []byte
		want string
	}{
		{"empty", nil, "missing header"},
		{"past format", join(`{"format":7,"world_id":"w1"}`+"\n", lines[1]), ErrFormat.Error()},
		{"future format", join(`{"format":10,"world_id":"w1"}`+"\n", lines[1]), ErrFormat.Error()},
		{"unknown header field", join(`{"format":3,"world_id":"w1","x":1}` + "\n"), "unknown field"},
		{"corrupt record", join(lines[0], lines[1], "{not json}\n", lines[3]), "line 3"},
		{"bad hash", join(lines[0], strings.Replace(lines[1], `"hash":"`, `"hash":"zz`, 1)), "bad hash"},
		{"gap", join(lines[0], lines[1], lines[3]), ErrNotConsecutive.Error()},
		{"repeat", join(lines[0], lines[1], lines[1]), ErrNotConsecutive.Error()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf.Reset()
			buf.Write(tt.data)
			_, err := Decode(&buf)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Decode error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestWriterRejectsNonConsecutiveAppend(t *testing.T) {
	w, err := Create(filepath.Join(t.TempDir(), "log.jsonl"), "w1")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Append(sim.TickRecord{Tick: 7}); err != nil {
		t.Fatalf("first append at any tick: %v", err)
	}
	if err := w.Append(sim.TickRecord{Tick: 9}); !errors.Is(err, ErrNotConsecutive) {
		t.Fatalf("Append(9) after 7 = %v, want %v", err, ErrNotConsecutive)
	}
	if err := w.Append(sim.TickRecord{Tick: 8}); err != nil {
		t.Fatalf("Append(8) after 7: %v", err)
	}
}

func TestCreateRefusesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	if err := os.WriteFile(path, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(path, "w1"); err == nil {
		t.Fatal("Create overwrote an existing file")
	}
	if data, _ := os.ReadFile(path); string(data) != "keep me" {
		t.Fatalf("existing file changed to %q", data)
	}
}
