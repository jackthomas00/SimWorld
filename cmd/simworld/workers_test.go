package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackthomas00/simworld/internal/distrib"
)

// worker is a running simworld-worker process.
type worker struct {
	cmd  *exec.Cmd
	addr string
}

// startWorkers builds cmd/simworld-worker and starts n of them on free
// ports. They are killed when the test ends.
func startWorkers(t *testing.T, n int) []*worker {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "simworld-worker")
	build := exec.Command("go", "build", "-o", bin, "../simworld-worker")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build worker: %v\n%s", err, out)
	}
	var workers []*worker
	for range n {
		cmd := exec.Command(bin, "-addr", "127.0.0.1:0")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cmd.Process.Kill()
			cmd.Wait()
		})
		line, err := bufio.NewReader(stdout).ReadString('\n')
		addr, ok := strings.CutPrefix(strings.TrimSpace(line), "listening on ")
		if err != nil || !ok {
			t.Fatalf("worker said %q: %v", line, err)
		}
		workers = append(workers, &worker{cmd: cmd, addr: addr})
	}
	return workers
}

func addrs(workers []*worker) string {
	var a []string
	for _, w := range workers {
		a = append(a, w.addr)
	}
	return strings.Join(a, ",")
}

// The roadmap's exit check for remote workers: four seeds against four
// worker processes print exactly what a sequential run prints.
func TestRemoteWorkersMatchSequentialTrace(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts worker processes")
	}
	workers := startWorkers(t, 4)
	args := append(small, "-seeds", "1-4", "-ticks", "200", "-every", "20", "-trace")
	want, stderr, code := runCLI(t, args...)
	if code != 0 {
		t.Fatalf("sequential run exited %d: %s", code, stderr)
	}
	got, stderr, code := runCLI(t, append(args, "-worker-addrs", addrs(workers), "-region", "7x5")...)
	if code != 0 {
		t.Fatalf("distributed run exited %d: %s", code, stderr)
	}
	if got != want {
		t.Fatalf("distributed output differs:\n%s\nsequential:\n%s", got, want)
	}
	for i, w := range workers {
		h, err := distrib.NewRemoteExecutor(w.addr, nil).Health(context.Background())
		if err != nil || h.Tasks == 0 {
			t.Errorf("worker %d: health %+v, %v", i, h, err)
		}
	}
}

// One worker process is killed in the middle of a run. Its regions are
// retried on the others and the output is unchanged.
func TestKilledWorkerDoesNotChangeTrace(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts worker processes")
	}
	workers := startWorkers(t, 4)
	args := append(small, "-seeds", "7", "-ticks", "400", "-every", "20", "-trace")
	want, stderr, code := runCLI(t, args...)
	if code != 0 {
		t.Fatalf("sequential run exited %d: %s", code, stderr)
	}

	type outcome struct {
		stdout, stderr string
		code           int
	}
	done := make(chan outcome, 1)
	go func() {
		out, errOut, code := runCLI(t, append(args, "-worker-addrs", addrs(workers), "-region", "8")...)
		done <- outcome{out, errOut, code}
	}()

	// Kill worker 2 once it has done some of the run's work.
	victim := distrib.NewRemoteExecutor(workers[2].addr, nil)
	killedAt := uint64(0)
	for deadline := time.Now().Add(time.Minute); killedAt == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("worker 2 never got work")
		}
		if h, err := victim.Health(context.Background()); err == nil && h.Tasks >= 100 {
			workers[2].cmd.Process.Kill()
			killedAt = h.Tasks
		}
	}
	res := <-done
	if res.code != 0 {
		t.Fatalf("distributed run exited %d: %s", res.code, res.stderr)
	}
	if res.stdout != want {
		t.Fatalf("output differs after killing a worker at %d tasks:\n%s\nsequential:\n%s", killedAt, res.stdout, want)
	}
	// 400 ticks of 9 regions is 900 tasks for each of the four workers; the
	// victim stopped at about a ninth of its share.
	if killedAt > 800 {
		t.Fatalf("worker was killed at %d tasks, too late to be mid-run", killedAt)
	}
}

func TestWorkerAddrsUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"-worker-addrs", "localhost:1", "-workers", "4"},
		{"-worker-addrs", "localhost:1", "-region", "0"},
		{"-worker-addrs", "localhost:1", "-region", "3x"},
		{"-worker-addrs", "localhost:1", "-deadline", "0s"},
		{"-worker-addrs", " , "},
	} {
		if _, _, code := runCLI(t, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	// Nothing listens on port 1: no worker is up.
	if _, stderr, code := runCLI(t, append(small, "-seeds", "1", "-ticks", "1", "-worker-addrs", "127.0.0.1:1")...); code != 1 || !strings.Contains(stderr, "no worker is up") {
		t.Errorf("exit %d, %q", code, stderr)
	}
}
