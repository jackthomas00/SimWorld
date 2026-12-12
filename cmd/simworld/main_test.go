package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/inputlog"
	"github.com/jackthomas00/simworld/internal/sim"
)

// small keeps CLI runs fast: a 24x24 world at the default densities.
var small = []string{"-width", "24", "-height", "24", "-plants", "108", "-herbivores", "28", "-predators", "4"}

func runCLI(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return out.String(), errOut.String(), code
}

// traceLines returns the "t=" sample lines of a -trace run, keyed by tick.
func traceLines(t *testing.T, stdout string) map[string]string {
	t.Helper()
	lines := make(map[string]string)
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 5 && strings.HasPrefix(fields[0], "t=") {
			lines[fields[0]] = strings.Join(fields[1:], " ")
		}
	}
	if len(lines) == 0 {
		t.Fatalf("no samples in output:\n%s", stdout)
	}
	return lines
}

func TestSaveAndResumeMatchUninterruptedTrace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "seed-{seed}.json")

	full, stderr, code := runCLI(t, append(small, "-seeds", "42", "-ticks", "200", "-every", "25", "-trace")...)
	if code != 0 {
		t.Fatalf("full run exited %d: %s", code, stderr)
	}
	if _, stderr, code = runCLI(t, append(small, "-seeds", "42", "-ticks", "75", "-every", "25", "-save", path)...); code != 0 {
		t.Fatalf("first half exited %d: %s", code, stderr)
	}
	saved := filepath.Join(dir, "seed-42.json")
	if !strings.Contains(stderr, saved) {
		t.Fatalf("save not reported: %q", stderr)
	}
	resumed, stderr, code := runCLI(t, "-resume", saved, "-ticks", "125", "-every", "25", "-trace")
	if code != 0 {
		t.Fatalf("resume exited %d: %s", code, stderr)
	}

	want, got := traceLines(t, full), traceLines(t, resumed)
	if len(got) != 6 { // t=75 (the checkpoint), then 100 through 200
		t.Fatalf("resumed run has %d samples, want 6: %v", len(got), got)
	}
	for tick, line := range got {
		if want[tick] != line {
			t.Errorf("%s: resumed %q, uninterrupted %q", tick, line, want[tick])
		}
	}
}

func TestWorkersDoNotChangeTrace(t *testing.T) {
	args := append(small, "-seeds", "42", "-ticks", "150", "-every", "25", "-trace")
	sequential, stderr, code := runCLI(t, args...)
	if code != 0 {
		t.Fatalf("sequential run exited %d: %s", code, stderr)
	}
	want := traceLines(t, sequential)
	for _, extra := range [][]string{{"-workers", "4", "-tile", "5"}, {"-workers", "16", "-tile", "1"}} {
		parallel, stderr, code := runCLI(t, append(args, extra...)...)
		if code != 0 {
			t.Fatalf("%v exited %d: %s", extra, code, stderr)
		}
		got := traceLines(t, parallel)
		if len(got) != len(want) {
			t.Fatalf("%v: %d samples, want %d", extra, len(got), len(want))
		}
		for tick, line := range want {
			if got[tick] != line {
				t.Errorf("%v %s: %q, sequential %q", extra, tick, got[tick], line)
			}
		}
	}
}

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	cp := filepath.Join(dir, "cp.json")
	if _, stderr, code := runCLI(t, append(small, "-seeds", "1", "-ticks", "1", "-save", cp)...); code != 0 {
		t.Fatalf("save exited %d: %s", code, stderr)
	}

	for name, args := range map[string][]string{
		"save without placeholder": append(small, "-seeds", "1,2", "-ticks", "1", "-save", filepath.Join(dir, "x.json")),
		"resume with seeds":        {"-resume", cp, "-seeds", "3"},
		"resume with dimensions":   {"-resume", cp, "-width", "10"},
		"negative ticks":           {"-ticks", "-1"},
		"bad seeds":                {"-seeds", "a-b"},
		"extra arguments":          {"extra"},
		"negative workers":         {"-workers", "-1"},
		"zero tile":                {"-tile", "0"},
	} {
		if _, _, code := runCLI(t, args...); code != 2 {
			t.Errorf("%s: exit %d, want 2", name, code)
		}
	}
	if _, _, code := runCLI(t, "-resume", filepath.Join(dir, "missing.json")); code != 1 {
		t.Errorf("missing checkpoint: exit %d, want 1", code)
	}
}

// recordSession writes what cmd/simworld-game would: a checkpoint at tick 0
// and an input log of a session in which two players join and move.
func recordSession(t *testing.T, dir string, ticks int) (cpPath, logPath string, final sim.StateHash) {
	t.Helper()
	exp := sim.DefaultExperiment()
	exp.Config.Width, exp.Config.Height, exp.Config.RegionWidth, exp.Config.RegionHeight = 24, 24, 24, 24
	exp.Config.InitialPlants, exp.Config.InitialHerbivores, exp.Config.InitialPredators = 108, 28, 4
	w, err := exp.NewWorld(9)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	cpPath, logPath = filepath.Join(dir, "checkpoint.json"), filepath.Join(dir, "inputs.jsonl")
	if err := checkpoint.Save(cpPath, cp); err != nil {
		t.Fatal(err)
	}
	log, err := inputlog.Create(logPath, w.ID())
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	for i := range ticks {
		var in sim.TickInputs
		if i == 0 {
			in.Joins = []sim.Join{{Player: 1}, {Player: 2}}
		}
		state := w.State()
		for _, id := range state.CreatureIDs {
			if c := state.Creatures[id]; c.Controller != sim.NoPlayer && c.IsAlive() && c.Position.X > 0 {
				to := sim.Position{X: c.Position.X - 1, Y: c.Position.Y}
				in.Move = append(in.Move, sim.PlayerMove{Player: c.Controller, Intent: sim.MoveIntent{ActorID: id, To: to}})
			}
		}
		rec, _, err := w.StepRecorded(in)
		if err != nil {
			t.Fatal(err)
		}
		if err := log.Append(rec); err != nil {
			t.Fatal(err)
		}
	}
	return cpPath, logPath, w.StateHash()
}

func TestResumeReplaysInputLog(t *testing.T) {
	dir := t.TempDir()
	cpPath, logPath, final := recordSession(t, dir, 40)

	stdout, stderr, code := runCLI(t, "-resume", cpPath, "-log", logPath, "-ticks", "0", "-trace")
	if code != 0 {
		t.Fatalf("exited %d: %s", code, stderr)
	}
	if !strings.Contains(stderr, "replayed ticks 0 to 40") {
		t.Fatalf("replay not reported: %q", stderr)
	}
	if got := traceLines(t, stdout)["t=40"]; !strings.HasSuffix(got, final.String()) {
		t.Fatalf("t=40 sample %q does not end with the live hash %s", got, final)
	}

	// A tampered record diverges and fails the run.
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	rec := lines[21] // line 0 is the header, so this is tick 20
	if !strings.HasPrefix(rec, `{"tick":20,"hash":"`) {
		t.Fatalf("unexpected record line %q", rec)
	}
	at := len(`{"tick":20,"hash":"`)
	flipped := "0"
	if rec[at] == '0' {
		flipped = "1"
	}
	lines[21] = rec[:at] + flipped + rec[at+1:]
	if err := os.WriteFile(logPath, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := runCLI(t, "-resume", cpPath, "-log", logPath, "-ticks", "0"); code != 1 || !strings.Contains(stderr, "tick 20") {
		t.Fatalf("tampered log: exit %d, %q", code, stderr)
	}
}

func TestLogNeedsMatchingCheckpoint(t *testing.T) {
	dir := t.TempDir()
	cpPath, logPath, _ := recordSession(t, dir, 5)
	if _, stderr, code := runCLI(t, "-log", logPath, "-ticks", "0"); code != 2 || !strings.Contains(stderr, "-log needs -resume") {
		t.Fatalf("-log without -resume: exit %d, %q", code, stderr)
	}

	other := filepath.Join(dir, "other.jsonl")
	log, err := inputlog.Create(other, "some-other-world")
	if err != nil {
		t.Fatal(err)
	}
	log.Close()
	if _, stderr, code := runCLI(t, "-resume", cpPath, "-log", other, "-ticks", "0"); code != 1 || !strings.Contains(stderr, "is for world") {
		t.Fatalf("log of another world: exit %d, %q", code, stderr)
	}
}
