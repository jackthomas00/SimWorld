package checkpoint

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

func TestLoadNewestSkipsBadCheckpoints(t *testing.T) {
	dir := t.TempDir()
	if _, _, _, err := LoadNewest(filepath.Join(dir, "missing")); !errors.Is(err, ErrNoCheckpoint) {
		t.Fatalf("missing dir: %v", err)
	}
	w := testWorld(t)
	var saved []sim.Checkpoint
	for range 4 {
		cp, err := w.Checkpoint()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SaveInDir(dir, cp); err != nil {
			t.Fatal(err)
		}
		saved = append(saved, cp)
		for range 10 {
			if err := w.Step(); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Ticks 0, 10, 20, 30 are saved. Break the newest two in different ways,
	// and leave a stray temporary file and an unrelated file.
	newest := filepath.Join(dir, FileName(30))
	data, err := os.ReadFile(newest)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(newest, data[:len(data)/2], 0o644) // truncated
	second := filepath.Join(dir, FileName(20))
	data, _ = os.ReadFile(second)
	for i := len(data) / 2; i < len(data); i++ {
		if data[i] >= '1' && data[i] <= '8' {
			data[i]++ // one digit changed: the hash no longer matches
			break
		}
	}
	os.WriteFile(second, data, 0o644)
	os.WriteFile(filepath.Join(dir, FileName(40)+".tmp-123"), []byte("partial"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)

	cp, path, skipped, err := LoadNewest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, FileName(10)) || !reflect.DeepEqual(cp, saved[1]) {
		t.Fatalf("loaded %s", path)
	}
	if len(skipped) != 2 || skipped[0].Path != newest || skipped[1].Path != second {
		t.Fatalf("skipped %+v", skipped)
	}

	// A file whose name disagrees with its tick is not trusted either.
	os.Rename(filepath.Join(dir, FileName(10)), filepath.Join(dir, FileName(15)))
	if _, path, _, _ = LoadNewest(dir); path != filepath.Join(dir, FileName(0)) {
		t.Fatalf("loaded %s, want tick 0", path)
	}
	for _, name := range []string{FileName(0), FileName(15)} {
		os.Remove(filepath.Join(dir, name))
	}
	if _, _, skipped, err := LoadNewest(dir); !errors.Is(err, ErrNoCheckpoint) || len(skipped) != 2 {
		t.Fatalf("err %v, skipped %d", err, len(skipped))
	}
}
