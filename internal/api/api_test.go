package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/sim"
)

// smallWorld is the create body for the 24x24 seed-42 test world.
const smallWorld = `{"id":"%s","config":{"width":24,"height":24,"initial_plants":108,"initial_herbivores":28,"initial_predators":4,"seed":42}}`

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := NewServer()
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		srv.Close()
	})
	return ts
}

func do(t *testing.T, ts *httptest.Server, method, path, body string) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, ts.URL+path, r)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, data
}

func doJSON(t *testing.T, ts *httptest.Server, method, path, body string, want int, into any) {
	t.Helper()
	code, data := do(t, ts, method, path, body)
	if code != want {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, code, want, data)
	}
	if into != nil {
		if err := json.Unmarshal(data, into); err != nil {
			t.Fatalf("%s %s: decode %s: %v", method, path, data, err)
		}
	}
}

func create(t *testing.T, ts *httptest.Server, id string) statusJSON {
	t.Helper()
	var st statusJSON
	doJSON(t, ts, "POST", "/v1/worlds", strings.Replace(smallWorld, "%s", id, 1), http.StatusCreated, &st)
	return st
}

// referenceHashes runs the same world directly through sim.
func referenceHashes(t *testing.T, ticks int) []string {
	t.Helper()
	e := sim.DefaultExperiment()
	config := sim.WorldConfig{
		Width: 24, Height: 24, RegionWidth: 24, RegionHeight: 24,
		InitialPlants: 108, InitialHerbivores: 28, InitialPredators: 4, Seed: 42,
	}
	w, err := sim.NewPopulatedWorld("ref", config, e.Initial, sim.WithRules(e.Rules), sim.WithBehavior(e.Behavior))
	if err != nil {
		t.Fatal(err)
	}
	hashes := []string{w.StateHash().String()}
	for range ticks {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, w.StateHash().String())
	}
	return hashes
}

func TestCreateStepInspectMatchesDirectRun(t *testing.T) {
	const ticks = 100
	want := referenceHashes(t, ticks)
	ts := newTestServer(t)

	st := create(t, ts, "a")
	if st.ID != "a" || st.Tick != 0 || st.Hash != want[0] || st.Running {
		t.Fatalf("created %+v, want paused tick 0 with %s", st, want[0])
	}
	if st.Census.Herbivores != 28 || st.Census.Predators != 4 || st.Census.Plants != 108 {
		t.Fatalf("census %+v", st.Census)
	}

	doJSON(t, ts, "POST", "/v1/worlds/a/step", "", http.StatusOK, &st)
	if st.Tick != 1 || st.Hash != want[1] {
		t.Fatalf("after one step: tick %d hash %s, want %s", st.Tick, st.Hash, want[1])
	}
	doJSON(t, ts, "POST", "/v1/worlds/a/step", `{"ticks":99}`, http.StatusOK, &st)
	if st.Tick != ticks || st.Hash != want[ticks] {
		t.Fatalf("after 100 steps: tick %d hash %s, want %s", st.Tick, st.Hash, want[ticks])
	}

	doJSON(t, ts, "GET", "/v1/worlds/a", "", http.StatusOK, &st)
	if st.Tick != ticks || st.Hash != want[ticks] {
		t.Fatalf("GET: tick %d hash %s", st.Tick, st.Hash)
	}
	if st.Config.Width == 0 || st.Config.Height == 0 {
		t.Fatalf("GET: status has no config: %+v", st.Config)
	}

	// The state endpoint's entities rebuild exactly the hashed state.
	var state stateJSON
	doJSON(t, ts, "GET", "/v1/worlds/a/state", "", http.StatusOK, &state)
	rebuilt := sim.WorldState{
		Tick: state.Status.Tick, NextEntity: state.NextEntity,
		Creatures: map[sim.EntityID]sim.Creature{}, Plants: map[sim.EntityID]sim.Plant{},
		Structures: map[sim.EntityID]sim.Structure{},
	}
	for _, c := range state.Creatures {
		rebuilt.CreatureIDs = append(rebuilt.CreatureIDs, c.ID)
		rebuilt.Creatures[c.ID] = c
	}
	for _, p := range state.Plants {
		rebuilt.PlantIDs = append(rebuilt.PlantIDs, p.ID)
		rebuilt.Plants[p.ID] = p
	}
	for _, st := range state.Structures {
		rebuilt.StructureIDs = append(rebuilt.StructureIDs, st.ID)
		rebuilt.Structures[st.ID] = st
	}
	if got := rebuilt.Hash().String(); got != want[ticks] || state.Status.Hash != want[ticks] {
		t.Fatalf("state endpoint hashes to %s (status %s), want %s", got, state.Status.Hash, want[ticks])
	}
}

func TestStartPauseAndUntil(t *testing.T) {
	const until = 150
	want := referenceHashes(t, until)
	ts := newTestServer(t)
	create(t, ts, "run")

	var st statusJSON
	doJSON(t, ts, "POST", "/v1/worlds/run/start", `{"until_tick":150}`, http.StatusOK, &st)
	if !st.Running && st.Tick != until {
		t.Fatalf("start: %+v", st)
	}
	deadline := time.Now().Add(20 * time.Second)
	for st.Running {
		if time.Now().After(deadline) {
			t.Fatal("run did not reach its stop tick")
		}
		time.Sleep(5 * time.Millisecond)
		doJSON(t, ts, "GET", "/v1/worlds/run", "", http.StatusOK, &st)
	}
	if st.Tick != until || st.Hash != want[until] {
		t.Fatalf("stopped at tick %d hash %s, want %d %s", st.Tick, st.Hash, until, want[until])
	}

	// A slow run can be paused, and refuses steps while running.
	doJSON(t, ts, "POST", "/v1/worlds/run/resume", `{"interval_ms":3600000}`, http.StatusOK, &st)
	if !st.Running || st.IntervalMS != 3600000 {
		t.Fatalf("resume: %+v", st)
	}
	doJSON(t, ts, "POST", "/v1/worlds/run/start", "", http.StatusConflict, nil)
	doJSON(t, ts, "POST", "/v1/worlds/run/step", "", http.StatusConflict, nil)
	doJSON(t, ts, "POST", "/v1/worlds/run/pause", "", http.StatusOK, &st)
	if st.Running || st.Tick != until {
		t.Fatalf("pause: %+v", st)
	}
	doJSON(t, ts, "POST", "/v1/worlds/run/start", `{"until_tick":10}`, http.StatusBadRequest, nil)
}

func TestCheckpointDownloadCreateAndRestore(t *testing.T) {
	const n, m = 60, 60
	want := referenceHashes(t, n+m)
	ts := newTestServer(t)
	create(t, ts, "src")
	doJSON(t, ts, "POST", "/v1/worlds/src/step", `{"ticks":60}`, http.StatusOK, nil)

	code, cpData := do(t, ts, "GET", "/v1/worlds/src/checkpoint", "")
	if code != http.StatusOK {
		t.Fatalf("checkpoint: %d %s", code, cpData)
	}
	cp, err := checkpoint.Decode(bytes.NewReader(cpData))
	if err != nil {
		t.Fatalf("downloaded checkpoint does not load: %v", err)
	}
	if cp.State.Tick != n || cp.State.Hash().String() != want[n] {
		t.Fatalf("checkpoint at tick %d", cp.State.Tick)
	}

	// A new world created from the checkpoint continues identically.
	body, _ := json.Marshal(map[string]any{"id": "copy", "checkpoint": json.RawMessage(cpData)})
	var st statusJSON
	doJSON(t, ts, "POST", "/v1/worlds", string(body), http.StatusCreated, &st)
	if st.ID != "copy" || st.Tick != n || st.Hash != want[n] {
		t.Fatalf("created from checkpoint: %+v", st)
	}
	doJSON(t, ts, "POST", "/v1/worlds/copy/step", `{"ticks":60}`, http.StatusOK, &st)
	if st.Hash != want[n+m] {
		t.Fatalf("copy at tick %d: %s, want %s", st.Tick, st.Hash, want[n+m])
	}

	// Restoring rewinds the source world, which then replays the same ticks.
	doJSON(t, ts, "POST", "/v1/worlds/src/step", `{"ticks":7}`, http.StatusOK, nil)
	doJSON(t, ts, "POST", "/v1/worlds/src/restore", string(cpData), http.StatusOK, &st)
	if st.ID != "src" || st.Tick != n || st.Hash != want[n] {
		t.Fatalf("restored: %+v", st)
	}
	doJSON(t, ts, "POST", "/v1/worlds/src/step", `{"ticks":60}`, http.StatusOK, &st)
	if st.Hash != want[n+m] {
		t.Fatalf("restored world at tick %d: %s, want %s", st.Tick, st.Hash, want[n+m])
	}

	// A tampered checkpoint is refused, leaving the world as it was.
	tampered := bytes.Replace(cpData, []byte(`"tick":60`), []byte(`"tick":61`), 1)
	doJSON(t, ts, "POST", "/v1/worlds/src/restore", string(tampered), http.StatusBadRequest, nil)
	doJSON(t, ts, "GET", "/v1/worlds/src", "", http.StatusOK, &st)
	if st.Tick != n+m {
		t.Fatalf("after refused restore: tick %d", st.Tick)
	}
}

func TestCreateValidation(t *testing.T) {
	ts := newTestServer(t)
	create(t, ts, "dup")

	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"duplicate id", strings.Replace(smallWorld, "%s", "dup", 1), http.StatusConflict},
		{"bad id", `{"id":"no spaces"}`, http.StatusBadRequest},
		{"unknown field", `{"colour":"red"}`, http.StatusBadRequest},
		{"unknown config field", `{"config":{"depth":3}}`, http.StatusBadRequest},
		{"empty body", ``, http.StatusBadRequest},
		{"trailing data", `{} {}`, http.StatusBadRequest},
		{"too many creatures", `{"config":{"width":2,"height":2,"initial_herbivores":5}}`, http.StatusBadRequest},
		{"too many cells", `{"config":{"width":100000,"height":100000}}`, http.StatusBadRequest},
		{"bad behavior", `{"behavior":{"SenseRadius":0}}`, http.StatusBadRequest},
		{"checkpoint plus config", `{"checkpoint":{},"config":{}}`, http.StatusBadRequest},
		{"bad checkpoint", `{"checkpoint":{"format":99}}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, data := do(t, ts, "POST", "/v1/worlds", tc.body)
			if code != tc.want {
				t.Fatalf("status %d, want %d: %s", code, tc.want, data)
			}
			var e struct{ Error string }
			if json.Unmarshal(data, &e) != nil || e.Error == "" {
				t.Fatalf("no error message: %s", data)
			}
		})
	}
}

func TestDefaultsGenerateIDsAndList(t *testing.T) {
	ts := newTestServer(t)
	var st statusJSON
	// Overlaid fields keep the defaults for everything left out.
	doJSON(t, ts, "POST", "/v1/worlds", `{"config":{"width":16,"height":16,"initial_plants":40,"initial_herbivores":8,"initial_predators":1}}`, http.StatusCreated, &st)
	if st.ID != "w1" {
		t.Fatalf("generated id %q, want w1", st.ID)
	}
	create(t, ts, "w2") // generator skips taken IDs
	doJSON(t, ts, "POST", "/v1/worlds", `{"config":{"width":8,"height":8,"initial_plants":4,"initial_herbivores":1,"initial_predators":0}}`, http.StatusCreated, &st)
	if st.ID != "w3" {
		t.Fatalf("generated id %q, want w3", st.ID)
	}

	var list struct{ Worlds []statusJSON }
	doJSON(t, ts, "GET", "/v1/worlds", "", http.StatusOK, &list)
	var ids []string
	for _, w := range list.Worlds {
		ids = append(ids, w.ID)
	}
	if strings.Join(ids, ",") != "w1,w2,w3" {
		t.Fatalf("listed %v", ids)
	}

	code, _ := do(t, ts, "DELETE", "/v1/worlds/w2", "")
	if code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	for _, path := range []string{"/v1/worlds/w2", "/v1/worlds/w2/state", "/v1/worlds/nope"} {
		doJSON(t, ts, "GET", path, "", http.StatusNotFound, nil)
	}
	doJSON(t, ts, "DELETE", "/v1/worlds/w2", "", http.StatusNotFound, nil)
}

func TestStepErrors(t *testing.T) {
	ts := newTestServer(t)
	create(t, ts, "s")
	doJSON(t, ts, "POST", "/v1/worlds/s/step", `{"ticks":0}`, http.StatusBadRequest, nil)
	doJSON(t, ts, "POST", "/v1/worlds/s/step", `{"ticks":1000000}`, http.StatusBadRequest, nil)
	doJSON(t, ts, "POST", "/v1/worlds/s/step", `{"tick":1}`, http.StatusBadRequest, nil)

	// Invalid rules are caught when their phase runs: the tick fails and the
	// world stays at tick 0.
	doJSON(t, ts, "POST", "/v1/worlds", `{"id":"bad","config":{"width":8,"height":8,"initial_plants":4,"initial_herbivores":1,"initial_predators":0},"rules":{"Environment":{"PlantGrowth":-1}}}`, http.StatusCreated, nil)
	var resp struct {
		Error  string
		Status statusJSON
	}
	doJSON(t, ts, "POST", "/v1/worlds/bad/step", `{"ticks":5}`, http.StatusUnprocessableEntity, &resp)
	if resp.Error == "" || resp.Status.Tick != 0 || resp.Status.LastError == "" {
		t.Fatalf("failed step response: %+v", resp)
	}
}
