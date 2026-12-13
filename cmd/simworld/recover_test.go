package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/sim"
)

// copyDir copies the regular files of src into a new directory.
func copyDir(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

// newestTicks lists the ticks of the checkpoints in dir, newest first.
func newestTicks(t *testing.T, dir string) []int {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	var ticks []int
	for i := len(entries) - 1; i >= 0; i-- {
		name := entries[i].Name()
		if d, ok := strings.CutPrefix(name, "checkpoint-"); ok {
			if d, ok = strings.CutSuffix(d, ".json"); ok {
				n, _ := strconv.Atoi(d)
				ticks = append(ticks, n)
			}
		}
	}
	return ticks
}

// The roadmap's exit check for coordinator crash recovery: the coordinator
// (cmd/simworld, generating intents on worker processes) is killed mid-run,
// restarted with -recover, and every tick's hash matches an uninterrupted
// run, also when its newest checkpoints are truncated or corrupt.
func TestCoordinatorRecoversAfterKill(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and kills processes")
	}
	const seed, ticks, every = 7, 800, 40
	args := []string{"-seeds", strconv.Itoa(seed), "-ticks", strconv.Itoa(ticks), "-every", "1", "-trace"}
	full, stderr, code := runCLI(t, args...)
	if code != 0 {
		t.Fatalf("uninterrupted run exited %d: %s", code, stderr)
	}
	want := traceLines(t, full)

	workers := startWorkers(t, 3)
	bin := filepath.Join(t.TempDir(), "simworld")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	root := t.TempDir()
	distributed := append(args, "-worker-addrs", addrs(workers), "-region", "40")
	cmd := exec.Command(bin, append(distributed, "-checkpoint-dir", root, "-checkpoint-every", strconv.Itoa(every))...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "seed-"+strconv.Itoa(seed))
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(time.Millisecond) {
		if ts := newestTicks(t, dir); len(ts) > 0 && ts[0] >= 200 {
			break
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			t.Fatal("no checkpoint at tick 200")
		}
	}
	cmd.Process.Kill()
	if err := cmd.Wait(); err == nil || !strings.Contains(err.Error(), "killed") {
		t.Fatalf("the run was not killed mid-way: %v", err)
	}
	saved := newestTicks(t, dir)
	if saved[0] >= ticks {
		t.Fatalf("the run had already finished (checkpoint at %d)", saved[0])
	}

	truncate := func(t *testing.T, path string) {
		data, _ := os.ReadFile(path)
		os.WriteFile(path, data[:len(data)/3], 0o644)
	}
	corrupt := func(t *testing.T, path string) {
		data, _ := os.ReadFile(path)
		for i := len(data) / 2; i < len(data); i++ {
			if data[i] >= '1' && data[i] <= '8' {
				data[i]++
				break
			}
		}
		os.WriteFile(path, data, 0o644)
	}
	tests := []struct {
		name     string
		damage   func(t *testing.T, dir string)
		wantFrom int
	}{
		{"newest intact", func(*testing.T, string) {}, saved[0]},
		{"newest truncated", func(t *testing.T, d string) {
			truncate(t, filepath.Join(d, checkpoint.FileName(sim.Tick(saved[0]))))
		}, saved[1]},
		{"two newest corrupt", func(t *testing.T, d string) {
			corrupt(t, filepath.Join(d, checkpoint.FileName(sim.Tick(saved[0]))))
			corrupt(t, filepath.Join(d, checkpoint.FileName(sim.Tick(saved[1]))))
		}, saved[2]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := t.TempDir()
			d := copyDir(t, dir)
			os.Rename(d, filepath.Join(r, "seed-"+strconv.Itoa(seed)))
			tt.damage(t, filepath.Join(r, "seed-"+strconv.Itoa(seed)))
			out, stderr, code := runCLI(t, append(distributed, "-checkpoint-dir", r, "-recover")...)
			if code != 0 {
				t.Fatalf("recovery exited %d: %s", code, stderr)
			}
			if !strings.Contains(stderr, "recovered tick "+strconv.Itoa(tt.wantFrom)+" ") {
				t.Fatalf("did not recover from tick %d: %s", tt.wantFrom, stderr)
			}
			got := traceLines(t, out)
			if len(got) != ticks-tt.wantFrom+1 {
				t.Fatalf("%d samples after recovery, want %d", len(got), ticks-tt.wantFrom+1)
			}
			for tick, line := range got {
				if want[tick] != line {
					t.Fatalf("%s: recovered %q, uninterrupted %q", tick, line, want[tick])
				}
			}
		})
	}
}

func TestRecoverUsage(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"-recover"},
		{"-checkpoint-dir", dir, "-checkpoint-every", "0"},
		{"-checkpoint-dir", dir, "-resume", "x.json"},
	} {
		if _, _, code := runCLI(t, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	// Recovering with no checkpoints starts fresh and writes them; a second
	// recovery with other world flags refuses the checkpoint.
	args := append(small, "-seeds", "3", "-ticks", "30", "-checkpoint-dir", dir, "-checkpoint-every", "10", "-recover")
	if _, stderr, code := runCLI(t, args...); code != 0 || !strings.Contains(stderr, "starting fresh") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if ts := newestTicks(t, filepath.Join(dir, "seed-3")); len(ts) != 4 || ts[0] != 30 {
		t.Fatalf("checkpoints at %v, want 30, 20, 10, 0", ts)
	}
	other := append(args, "-plants", "100")
	if _, stderr, code := runCLI(t, other...); code != 1 || !strings.Contains(stderr, "different world") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
}
