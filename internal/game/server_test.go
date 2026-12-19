package game

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/inputlog"
	"github.com/jackthomas00/simworld/internal/sim"
)

// testWorld is a 24x24 default ecosystem. People start with 30 energy there,
// so one that does not eat starves during a test.
func testWorld(t *testing.T) *sim.World {
	t.Helper()
	e := sim.DefaultExperiment()
	config := e.Config
	scale := func(n int) int { return n * 24 * 24 / int(config.Width*config.Height) }
	config.InitialPlants = scale(config.InitialPlants)
	config.InitialHerbivores = scale(config.InitialHerbivores)
	config.InitialPredators = scale(config.InitialPredators)
	config.Width, config.Height, config.RegionWidth, config.RegionHeight = 24, 24, 24, 24
	config.Seed = 5
	rules := e.Rules
	w, err := sim.NewPopulatedWorld("game-test", config, e.Initial, sim.WithRules(rules), sim.WithBehavior(e.Behavior))
	if err != nil {
		t.Fatal(err)
	}
	return w
}

type harness struct {
	t   *testing.T
	s   *Server
	dir string
	url string
}

func newHarness(t *testing.T, w *sim.World, opts Options) *harness {
	t.Helper()
	if opts.Dir == "" {
		opts.Dir = t.TempDir()
	}
	s, err := New(w, opts)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		ts.Close()
		s.Close()
	})
	return &harness{t: t, s: s, dir: opts.Dir, url: ts.URL}
}

func (h *harness) tick(n int) {
	h.t.Helper()
	for range n {
		if err := h.s.Tick(); err != nil {
			h.t.Fatal(err)
		}
	}
}

func (h *harness) post(path, token, body string) *http.Response {
	h.t.Helper()
	req, err := http.NewRequest(http.MethodPost, h.url+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func (h *harness) join() joinJSON {
	h.t.Helper()
	res, err := http.Post(h.url+"/game/join", "application/json", nil)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		h.t.Fatalf("join: status %d", res.StatusCode)
	}
	var j joinJSON
	if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
		h.t.Fatal(err)
	}
	return j
}

// creatureOf is the session's creature, as the server tracks it.
func (h *harness) creatureOf(token string) sim.EntityID {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	if ses, ok := h.s.sessions[token]; ok {
		return ses.creature
	}
	return 0
}

// freeNeighbor is a cell next to the creature with no living creature in it.
func freeNeighbor(t *testing.T, w *sim.World, id sim.EntityID) sim.Position {
	t.Helper()
	state := w.State()
	c := state.Creatures[id]
	taken := map[sim.Position]bool{}
	for _, other := range state.Creatures {
		taken[other.Position] = true
	}
	cfg := w.Config()
	for dy := int32(-1); dy <= 1; dy++ {
		for dx := int32(-1); dx <= 1; dx++ {
			p := sim.Position{X: c.Position.X + dx, Y: c.Position.Y + dy}
			if (dx != 0 || dy != 0) && p.X >= 0 && p.Y >= 0 && p.X < cfg.Width && p.Y < cfg.Height && !taken[p] {
				return p
			}
		}
	}
	t.Fatalf("creature %d is boxed in", id)
	return sim.Position{}
}

func TestJoinGetsCreatureAtNextTick(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{})
	a, b := h.join(), h.join()
	if a.Player == b.Player || a.Token == b.Token {
		t.Fatalf("sessions share a player or token: %+v %+v", a, b)
	}
	if h.creatureOf(a.Token) != 0 {
		t.Fatal("creature assigned before any tick")
	}

	h.tick(1)
	ca, cb := h.creatureOf(a.Token), h.creatureOf(b.Token)
	if ca == 0 || cb == 0 || ca == cb {
		t.Fatalf("creatures after one tick: %d and %d", ca, cb)
	}
	if c, _ := w.Creature(ca); c.Controller != a.Player || c.Kind != sim.KindPerson {
		t.Fatalf("player %d's creature: %+v", a.Player, c)
	}
}

func TestInputDrivesCreatureAndLastInputWins(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{})
	j := h.join()
	if res := h.post("/game/input", j.Token, `{"move":{"x":0,"y":0}}`); res.StatusCode != http.StatusConflict {
		t.Fatalf("input before the creature exists: status %d, want 409", res.StatusCode)
	}
	h.tick(1)
	id := h.creatureOf(j.Token)
	to := freeNeighbor(t, w, id)

	// Two moves before a tick: only the second is submitted.
	first, _ := json.Marshal(map[string]sim.Position{"move": {X: to.X + 5, Y: to.Y}})
	second, _ := json.Marshal(map[string]sim.Position{"move": to})
	for _, body := range [][]byte{first, second} {
		if res := h.post("/game/input", j.Token, string(body)); res.StatusCode != http.StatusAccepted {
			t.Fatalf("input: status %d", res.StatusCode)
		}
	}
	h.tick(1)

	log := loadLog(t, h.dir)
	last := log.Records[len(log.Records)-1]
	want := []sim.PlayerMove{{Player: j.Player, Intent: sim.MoveIntent{ActorID: id, To: to}}}
	if len(last.Inputs.Move) != 1 || last.Inputs.Move[0] != want[0] {
		t.Fatalf("recorded moves = %+v, want %+v", last.Inputs.Move, want)
	}
}

func TestInputRequiresSessionAndValidBody(t *testing.T) {
	h := newHarness(t, testWorld(t), Options{})
	j := h.join()
	h.tick(1)
	for _, tt := range []struct {
		token, body string
		want        int
	}{
		{"", `{"move":{"x":1,"y":1}}`, http.StatusUnauthorized},
		{"not-a-token", `{"move":{"x":1,"y":1}}`, http.StatusUnauthorized},
		{j.Token, `{}`, http.StatusBadRequest},
		{j.Token, `{"teleport":{"x":1,"y":1}}`, http.StatusBadRequest},
		{j.Token, `{"move":`, http.StatusBadRequest},
	} {
		if res := h.post("/game/input", tt.token, tt.body); res.StatusCode != tt.want {
			t.Errorf("token %q body %s: status %d, want %d", tt.token, tt.body, res.StatusCode, tt.want)
		}
	}
}

func TestLeaveRemovesPersonAndEndsSession(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{})
	j := h.join()
	h.tick(1)
	id := h.creatureOf(j.Token)

	if res := h.post("/game/leave", j.Token, ""); res.StatusCode != http.StatusAccepted {
		t.Fatalf("leave: status %d", res.StatusCode)
	}
	h.tick(1)
	if _, ok := w.Creature(id); ok {
		t.Fatalf("person %d is still in the world after leaving", id)
	}
	if res := h.post("/game/input", j.Token, `{"move":{"x":1,"y":1}}`); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("input after leave: status %d, want 401", res.StatusCode)
	}
}

// When a player's person dies, the player gets a new one.
func TestPlayerRejoinsAfterDeath(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{})
	j := h.join()
	h.tick(1)
	first := h.creatureOf(j.Token)

	for range 40 {
		h.tick(1)
		if id := h.creatureOf(j.Token); id != 0 && id != first {
			if _, alive := w.Creature(first); alive {
				t.Fatalf("player moved to creature %d while %d lives", id, first)
			}
			return
		}
	}
	t.Fatalf("player never got a new creature after %d died", first)
}

// A player hears about every bite and what killed them, then waits before the
// next person.
func TestDeathIsExplainedAndRespawnWaits(t *testing.T) {
	rules := sim.DefaultRules()
	rules.People.Health, rules.Feeding.PersonBiteEvery = 3, 2
	rules.People.SpawnClearance = 0
	w := sim.NewWorld("den", sim.WorldConfig{Width: 3, Height: 3, RegionWidth: 3, RegionHeight: 3, Seed: 1},
		sim.WithRules(rules), sim.WithBehavior(sim.DefaultBehaviorRules()))
	w.AddCreature(sim.Creature{Kind: sim.KindPredator, Position: sim.Position{X: 1, Y: 1}, Energy: 25, Health: 1})
	h := newHarness(t, w, Options{RespawnTicks: 3})
	j := h.join()
	h.tick(1)

	bites, died := 0, ""
	for range 10 {
		h.tick(1)
		h.s.mu.Lock()
		ses := h.s.sessions[j.Token]
		bites, died = bites+len(ses.bites), ses.died
		h.s.mu.Unlock()
		if died != "" {
			break
		}
	}
	if bites != 3 || died != "predator" {
		t.Fatalf("%d bites, died of %q; want 3 and predator", bites, died)
	}
	for i := range 3 {
		if id := h.creatureOf(j.Token); id != 0 {
			t.Fatalf("back as %d after %d ticks", id, i)
		}
		h.tick(1)
	}
	if h.tick(1); h.creatureOf(j.Token) == 0 {
		t.Fatal("no new person after the wait")
	}
}

// Over HTTP alone, a player empties a tree into their arms, closes a shelter
// around themselves and takes a wall down again, and the recording replays.
func TestPlayerBuildsAShelter(t *testing.T) {
	rules := sim.DefaultRules()
	rules.People.Energy, rules.People.Full = 1000, 0
	config := sim.WorldConfig{Width: 9, Height: 9, RegionWidth: 9, RegionHeight: 9, Seed: 1}
	w := sim.NewWorld("plot", config, sim.WithRules(rules), sim.WithBehavior(sim.DefaultBehaviorRules()))
	for x := int32(0); x < 9; x += 2 { // a tree next to wherever the person appears
		for y := int32(0); y < 9; y += 2 {
			w.AddStructure(sim.Structure{Kind: sim.StructureTree, Position: sim.Position{X: x, Y: y}, Wood: 10})
		}
	}
	h := newHarness(t, w, Options{})
	j := h.join()
	h.tick(1)
	me, ok := w.Creature(h.creatureOf(j.Token))
	if !ok {
		t.Fatal("no person")
	}
	res, err := http.Get(h.url + "/game/events?token=" + j.Token) // held keys need an open stream
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	seq := 0
	hold := func(kind string, p sim.Position) {
		t.Helper()
		seq++
		body := fmt.Sprintf(`{"hold":{"press":{"kind":%q,"x":%d,"y":%d},"seq":%d}}`, kind, p.X, p.Y, seq)
		if res := h.post("/game/input", j.Token, body); res.StatusCode != http.StatusAccepted {
			t.Fatalf("%s: status %d", body, res.StatusCode)
		}
	}
	if res := h.post("/game/input", j.Token, `{"hold":{"press":{"kind":"dig","x":1,"y":1}}}`); res.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown work: status %d", res.StatusCode)
	}
	if res := h.post("/game/input", j.Token, `{"gather":{"target":1},"build":{"x":1,"y":1}}`); res.StatusCode != http.StatusBadRequest {
		t.Errorf("gather and build at once: status %d", res.StatusCode)
	}
	if res := h.post("/game/input", j.Token, `{"plant":{"x":1,"y":1},"build":{"x":1,"y":1}}`); res.StatusCode != http.StatusBadRequest {
		t.Errorf("plant and build at once: status %d", res.StatusCode)
	}

	standing := func() map[sim.Position]sim.Structure {
		out := map[sim.Position]sim.Structure{}
		for _, st := range w.State().Structures {
			out[st.Position] = st
		}
		return out
	}
	trees := standing()
	for p, st := range trees {
		if near(p, me.Position, 1) && st.Kind == sim.StructureTree {
			hold(pressGather, p)
			h.tick(12) // two ticks past the last wood: nothing more happens
			if _, left := standing()[p]; left {
				t.Fatalf("tree at %v still stands", p)
			}
			break
		}
	}
	if c, _ := w.Creature(me.ID); c.Wood != 10 {
		t.Fatalf("carrying %d wood, want 10", c.Wood)
	}
	var sides []sim.Position
	for _, d := range []sim.Position{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}} {
		p := sim.Position{X: me.Position.X + d.X, Y: me.Position.Y + d.Y}
		if _, filled := standing()[p]; !filled && p.InBounds(9, 9) {
			sides = append(sides, p)
			hold(pressBuild, p)
			h.tick(3) // held on after the wall stands
		}
	}
	for _, p := range sides {
		if st := standing()[p]; st.Kind != sim.StructureWall || st.Wood != 2 {
			t.Fatalf("at %v: %+v, want a whole wall", p, st)
		}
	}
	if c, _ := w.Creature(me.ID); c.Wood != int64(10-2*len(sides)) || len(sides) == 0 {
		t.Fatalf("%d wood left after %d walls", c.Wood, len(sides))
	}
	hold(pressGather, sides[0])
	h.tick(1)
	if st := standing()[sides[0]]; st.Wood != 1 {
		t.Fatalf("after one tick of taking it down: %+v", st)
	}
	h.tick(1)
	if _, left := standing()[sides[0]]; left {
		t.Fatal("the wall is still there")
	}

	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	cp, err := checkpoint.Load(filepath.Join(h.dir, CheckpointFile(0)))
	if err != nil {
		t.Fatal(err)
	}
	replay, err := sim.Restore(cp)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sim.Replay(replay, loadLog(t, h.dir).Records); err != nil {
		t.Fatal(err)
	}
	if replay.StateHash() != w.StateHash() {
		t.Fatal("the recording ends at a different state")
	}
}

func loadLog(t *testing.T, dir string) inputlog.Log {
	t.Helper()
	log, err := inputlog.Load(filepath.Join(dir, LogFile))
	if err != nil {
		t.Fatal(err)
	}
	return log
}

// The server's own files replay a session: every checkpoint it wrote, plus
// its input log, reaches the live world's hash.
func TestSessionReplaysFromServerFiles(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{CheckpointEvery: 10})
	a, b := h.join(), h.join()
	for i := range 35 {
		if i == 20 {
			h.post("/game/leave", b.Token, "")
		}
		for _, j := range []joinJSON{a, b} {
			if id := h.creatureOf(j.Token); id != 0 {
				to := freeNeighbor(t, w, id)
				body, _ := json.Marshal(map[string]any{"move": to, "feed": feedRequest{Target: 1, Amount: 3}})
				h.post("/game/input", j.Token, string(body))
			}
		}
		h.tick(1)
	}
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}

	log := loadLog(t, h.dir)
	if len(log.Records) != 35 || log.Torn {
		t.Fatalf("log has %d records, torn %v", len(log.Records), log.Torn)
	}
	for _, tick := range []sim.Tick{0, 10, 20, 30} {
		cp, err := checkpoint.Load(filepath.Join(h.dir, CheckpointFile(tick)))
		if err != nil {
			t.Fatalf("checkpoint at tick %d: %v", tick, err)
		}
		replay, err := sim.Restore(cp)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sim.Replay(replay, log.Records); err != nil {
			t.Fatalf("replay from tick %d: %v", tick, err)
		}
		if replay.StateHash() != w.StateHash() {
			t.Fatalf("replay from tick %d ends at a different state", tick)
		}
	}
}

func TestNewRefusesExistingLog(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, LogFile), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(testWorld(t), Options{Dir: dir}); err == nil {
		t.Fatal("New reused a directory that already holds an input log")
	}
}

type event struct {
	name string
	data string
}

func readEvent(t *testing.T, r *bufio.Reader) event {
	t.Helper()
	var e event
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read event: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "":
			return e
		case strings.HasPrefix(line, "event: "):
			e.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			e.data = strings.TrimPrefix(line, "data: ")
		}
	}
}

// A subscriber gets the current world at once, then a tick and a you event
// after every tick.
func TestEventsStreamTicks(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{})
	j := h.join()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.url+"/game/events?token="+j.Token, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	r := bufio.NewReader(res.Body)

	if e := readEvent(t, r); e.name != "tick" || !strings.Contains(e.data, `"tick":0`) {
		t.Fatalf("first event = %s %.60s", e.name, e.data)
	}
	if e := readEvent(t, r); e.name != "you" {
		t.Fatalf("second event = %s", e.name)
	}

	h.tick(1)
	tick := readEvent(t, r)
	var tj tickJSON
	if err := json.Unmarshal([]byte(tick.data), &tj); err != nil || tick.name != "tick" {
		t.Fatalf("tick event %s: %v", tick.name, err)
	}
	if tj.Tick != 1 || tj.Hash != w.StateHash().String() || tj.Width != 24 {
		t.Fatalf("tick event: tick %d, width %d, hash match %v", tj.Tick, tj.Width, tj.Hash == w.StateHash().String())
	}
	you := readEvent(t, r)
	var yj youJSON
	if err := json.Unmarshal([]byte(you.data), &yj); err != nil || you.name != "you" {
		t.Fatalf("you event %s: %v", you.name, err)
	}
	if yj.Player != j.Player || yj.Creature == 0 || len(yj.Outcomes) != 1 || !yj.Outcomes[0].Accepted {
		t.Fatalf("you event = %+v, want the accepted join", yj)
	}
	controlled := 0
	for _, c := range tj.Creatures {
		if c.Controller == j.Player {
			controlled++
		}
	}
	if controlled != 1 {
		t.Fatalf("tick event shows %d creatures controlled by the player", controlled)
	}

	if res, _ := http.Get(h.url + "/game/events?token=nope"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("events with a bad token: status %d", res.StatusCode)
	}
}

// Run ticks on its own while clients act concurrently; with -race this checks
// that handlers and the tick never share unguarded state.
func TestRunWithConcurrentClients(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.s.Run(ctx, 2*time.Millisecond) }()

	j := h.join()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && w.Tick() < 50 {
		h.post("/game/input", j.Token, `{"move":{"x":1,"y":1}}`)
		res, err := http.Get(h.url + "/game/state")
		if err == nil {
			res.Body.Close()
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if w.Tick() == 0 {
		t.Fatal("Run never ticked")
	}
}

func (h *harness) get(path, token string) *http.Response {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, h.url+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

// A session with no event stream and no input for IdleTicks ticks ends and
// removes its person; one with an open stream stays however long it idles.
func TestIdleSessionLeaves(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{IdleTicks: 5})
	idle, watching := h.join(), h.join()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.url+"/game/events?token="+watching.Token, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	h.tick(1)
	id := h.creatureOf(idle.Token)
	if id == 0 || h.creatureOf(watching.Token) == 0 {
		t.Fatal("players did not get creatures")
	}
	h.tick(3)
	if res := h.get("/game/session", idle.Token); res.StatusCode != http.StatusOK {
		t.Fatalf("session ended after 4 idle ticks: status %d", res.StatusCode)
	}
	h.tick(3)
	if res := h.get("/game/session", idle.Token); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("idle session still open: status %d", res.StatusCode)
	}
	if _, ok := w.Creature(id); ok {
		t.Fatalf("idle player's person %d is still in the world", id)
	}
	h.tick(10)
	if res := h.get("/game/session", watching.Token); res.StatusCode != http.StatusOK {
		t.Fatalf("session with an open stream ended: status %d", res.StatusCode)
	}
}

func TestSessionEndpointReportsCreature(t *testing.T) {
	h := newHarness(t, testWorld(t), Options{})
	j := h.join()
	h.tick(1)
	res := h.get("/game/session", j.Token)
	defer res.Body.Close()
	var y youJSON
	if err := json.NewDecoder(res.Body).Decode(&y); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("session: status %d, %v", res.StatusCode, err)
	}
	if y.Player != j.Player || y.Creature != h.creatureOf(j.Token) || y.Tick != 1 {
		t.Fatalf("session = %+v", y)
	}
	if res := h.get("/game/session", "nope"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token: status %d", res.StatusCode)
	}
}

func TestServesClient(t *testing.T) {
	h := newHarness(t, testWorld(t), Options{})
	res := h.get("/", "")
	defer res.Body.Close()
	var b strings.Builder
	if _, err := bufio.NewReader(res.Body).WriteTo(&b); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("GET /: status %d, %v", res.StatusCode, err)
	}
	if !strings.Contains(b.String(), "<title>SimWorld</title>") || !strings.Contains(b.String(), "/game/events") {
		t.Fatal("client page not served")
	}
}

// A move that passes the input checks but loses in the movement phase is
// reported to the player once, with the reason; one that happens is accepted.
func TestBlockedMoveIsReported(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{})
	j := h.join()
	h.tick(1)

	// findMove dry-runs every neighbor move on a copy of the world and
	// returns one that ends blocked (or not) with the person alive, ticking on
	// until one exists.
	findMove := func(wantBlocked bool) (sim.EntityID, sim.Position) {
		for range 200 {
			id := h.creatureOf(j.Token)
			if id == 0 { // died; a new person comes next tick
				h.tick(1)
				continue
			}
			cp, err := w.Checkpoint()
			if err != nil {
				t.Fatal(err)
			}
			here := cp.State.Creatures[id].Position
			for dy := int32(-1); dy <= 1; dy++ {
				for dx := int32(-1); dx <= 1; dx++ {
					to := sim.Position{X: here.X + dx, Y: here.Y + dy}
					if (dx == 0 && dy == 0) || !to.InBounds(24, 24) {
						continue
					}
					trial, err := sim.Restore(cp)
					if err != nil {
						t.Fatal(err)
					}
					in := sim.TickInputs{Move: []sim.PlayerMove{{Player: j.Player, Intent: sim.MoveIntent{ActorID: id, To: to}}}}
					if _, _, err := trial.StepRecorded(in); err != nil {
						t.Fatal(err)
					}
					if c, alive := trial.Creature(id); alive && (c.Position != to) == wantBlocked {
						return id, to
					}
				}
			}
			h.tick(1)
		}
		t.Fatalf("no move with blocked=%v in 200 ticks", wantBlocked)
		return 0, sim.Position{}
	}
	send := func(to sim.Position) []outcomeJSON {
		body, _ := json.Marshal(map[string]sim.Position{"move": to})
		if res := h.post("/game/input", j.Token, string(body)); res.StatusCode != http.StatusAccepted {
			t.Fatalf("input: status %d", res.StatusCode)
		}
		h.tick(1)
		h.s.mu.Lock()
		defer h.s.mu.Unlock()
		return h.s.sessions[j.Token].outcomes
	}

	id, to := findMove(true)
	got := send(to)
	if c, _ := w.Creature(id); c.Position == to {
		t.Fatalf("dry run said blocked, but the creature reached %v", to)
	}
	lost := []string{sim.MoveRejectedBlocked.String(), sim.MoveRejectedLostConflict.String(), sim.MoveRejectedCycle.String()}
	if len(got) != 1 || got[0].Input != "move" || got[0].Accepted || !slices.Contains(lost, got[0].Result) {
		t.Fatalf("blocked move: outcomes %+v", got)
	}

	id, to = findMove(false)
	got = send(to)
	if c, _ := w.Creature(id); c.Position != to {
		t.Fatalf("dry run said open, but the creature is at %v, not %v", c.Position, to)
	}
	if len(got) != 1 || !got[0].Accepted {
		t.Fatalf("move that happened: outcomes %+v", got)
	}
}

// A feed that passes the input checks but fails in the feeding phase reaches
// the player with its reason.
func TestFailedFeedIsReported(t *testing.T) {
	w := testWorld(t)
	h := newHarness(t, w, Options{})
	j := h.join()
	h.tick(1)

	me, _ := w.Creature(h.creatureOf(j.Token))
	var far sim.EntityID
	for _, p := range w.PlantList() {
		if max(p.Position.X-me.Position.X, me.Position.X-p.Position.X) > 1 {
			far = p.ID
			break
		}
	}
	if far == 0 {
		t.Fatal("no plant out of reach")
	}
	body, _ := json.Marshal(map[string]feedRequest{"feed": {Target: far, Amount: 1}})
	if res := h.post("/game/input", j.Token, string(body)); res.StatusCode != http.StatusAccepted {
		t.Fatalf("input: status %d", res.StatusCode)
	}
	h.tick(1)
	h.s.mu.Lock()
	got := h.s.sessions[j.Token].outcomes
	h.s.mu.Unlock()
	if want := []outcomeJSON{{Input: "feed", Result: sim.FeedRejectedOutOfReach.String(), Target: far}}; !slices.Equal(got, want) {
		t.Fatalf("outcomes %+v, want %+v", got, want)
	}
}
