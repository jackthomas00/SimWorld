package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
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
	} {
		if _, _, code := runCLI(t, args...); code != 2 {
			t.Errorf("%s: exit %d, want 2", name, code)
		}
	}
	if _, _, code := runCLI(t, "-resume", filepath.Join(dir, "missing.json")); code != 1 {
		t.Errorf("missing checkpoint: exit %d, want 1", code)
	}
}
